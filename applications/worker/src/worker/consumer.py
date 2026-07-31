import json
import threading
import time

import pika
import redis
import structlog

from worker.config import Settings
from worker.processor import OrderProcessor
from worker.telemetry import (
    dlq_messages_total,
    messages_consumed_total,
    messages_in_flight,
)

logger = structlog.get_logger()


class RabbitConsumer:
    def __init__(self, settings: Settings, processor: OrderProcessor):
        self.settings = settings
        self.processor = processor
        self.redis_client = redis.Redis.from_url(
            settings.redis_url,
            password=settings.redis_password,
            decode_responses=True,
        )
        self.connection = None
        self.channel = None
        self._should_stop = False
        self._in_flight = 0
        self._drained = threading.Condition()

    def connect(self):
        parameters = pika.URLParameters(self.settings.rabbitmq_url)
        self.connection = pika.BlockingConnection(parameters)
        self.channel = self.connection.channel()

        # Quality of Service (prefetch count)
        self.channel.confirm_delivery()
        self.channel.basic_qos(prefetch_count=self.settings.prefetch_count)

        # Declare queues & exchanges
        self.channel.exchange_declare(exchange=self.settings.dlx_name, exchange_type="direct", durable=True)
        self.channel.queue_declare(queue=self.settings.dlq_name, durable=True)
        self.channel.queue_bind(
            exchange=self.settings.dlx_name,
            queue=self.settings.dlq_name,
            routing_key=self.settings.dlq_name,
        )

        queue_args = {
            "x-dead-letter-exchange": self.settings.dlx_name,
            "x-dead-letter-routing-key": self.settings.dlq_name,
        }
        self.channel.queue_declare(queue=self.settings.queue_name, durable=True, arguments=queue_args)

        logger.info(
            "Connected to RabbitMQ",
            queue=self.settings.queue_name,
            prefetch=self.settings.prefetch_count,
        )

    def is_idempotent_duplicate(self, order_id: str) -> bool:
        redis_key = f"order:{order_id}:processed"
        # SETNX key value EX 86400 (24h)
        return not self.redis_client.set(redis_key, "1", nx=True, ex=86400)

    def _release_idempotency_claim(self, order_id: str | None) -> None:
        if order_id:
            self.redis_client.delete(f"order:{order_id}:processed")

    def _invalidate_order_cache(self, order_id: str | None) -> None:
        if not order_id:
            return
        try:
            self.redis_client.delete(f"order:{order_id}")
        except redis.RedisError as exc:
            logger.warn("Unable to invalidate processed order cache", order_id=order_id, error=str(exc))

    def _send_to_dlq(self, ch, method, properties, body, error_msg: str):
        headers = properties.headers or {}
        headers["x-death-reason"] = error_msg

        ch.basic_publish(
            exchange=self.settings.dlx_name,
            routing_key=self.settings.dlq_name,
            body=body,
            properties=pika.BasicProperties(
                delivery_mode=2,
                headers=headers,
                message_id=properties.message_id,
            ),
        )
        dlq_messages_total.inc()
        messages_consumed_total.labels(status="dlq").inc()
        ch.basic_ack(delivery_tag=method.delivery_tag)
        logger.warn("Message sent to DLQ", message_id=properties.message_id, error=error_msg)

    def on_message(self, ch, method, properties, body):
        with self._drained:
            self._in_flight += 1
        messages_in_flight.inc()
        try:
            try:
                data = json.loads(body.decode("utf-8"))
                order_id = data.get("id")
            except Exception:
                order_id = None

            if order_id and self.is_idempotent_duplicate(order_id):
                logger.info("Order already processed (idempotent check), acknowledging", order_id=order_id)
                messages_consumed_total.labels(status="duplicate").inc()
                ch.basic_ack(delivery_tag=method.delivery_tag)
                return

            headers = dict(properties.headers or {})
            retry_count = int(headers.get("x-retry-count", 0))

            try:
                self.processor.process_order(body)
                self._invalidate_order_cache(order_id)
                messages_consumed_total.labels(status="success").inc()
                ch.basic_ack(delivery_tag=method.delivery_tag)
            except Exception as exc:
                if retry_count < self.settings.max_retries:
                    retry_count += 1
                    headers["x-retry-count"] = retry_count
                    logger.warn("Retrying message processing", retry_count=retry_count, error=str(exc))
                    self._release_idempotency_claim(order_id)
                    time.sleep(min(2 ** (retry_count - 1), 30))
                    try:
                        published = ch.basic_publish(
                            exchange="",
                            routing_key=self.settings.queue_name,
                            body=body,
                            properties=pika.BasicProperties(
                                content_type=properties.content_type or "application/json",
                                delivery_mode=2,
                                headers=headers,
                                message_id=properties.message_id,
                            ),
                            mandatory=True,
                        )
                        if published is False:
                            raise RuntimeError("RabbitMQ did not confirm retry publication")
                    except Exception:
                        ch.basic_nack(delivery_tag=method.delivery_tag, requeue=True)
                        raise
                    ch.basic_ack(delivery_tag=method.delivery_tag)
                else:
                    self._release_idempotency_claim(order_id)
                    self._send_to_dlq(ch, method, properties, body, str(exc))

        finally:
            messages_in_flight.dec()
            with self._drained:
                self._in_flight -= 1
                self._drained.notify_all()

    def start_consuming(self):
        while not self._should_stop:
            try:
                if not self.connection or self.connection.is_closed:
                    self.connect()

                self.channel.basic_consume(
                    queue=self.settings.queue_name,
                    on_message_callback=self.on_message,
                    auto_ack=False,
                )
                logger.info("Worker started consuming messages...")
                self.channel.start_consuming()

            except pika.exceptions.AMQPConnectionError as e:
                logger.warn("RabbitMQ connection error, reconnecting in 5s...", error=str(e))
                time.sleep(5)
            except Exception as e:
                if self._should_stop:
                    break
                logger.error("Unexpected consumer error, restarting consumer loop in 5s...", error=str(e))
                time.sleep(5)

    def stop(self, timeout: float | None = None):
        self.request_stop()
        deadline = time.monotonic() + (timeout if timeout is not None else self.settings.shutdown_timeout)
        with self._drained:
            while self._in_flight > 0:
                remaining = deadline - time.monotonic()
                if remaining <= 0:
                    logger.warn("Worker drain timeout reached", in_flight=self._in_flight)
                    break
                self._drained.wait(timeout=remaining)
        if self.connection and self.connection.is_open:
            self.connection.close()
        logger.info("RabbitMQ consumer stopped cleanly")

    def request_stop(self):
        """Stop accepting deliveries; connection closure happens after draining."""
        self._should_stop = True
        if self.channel and self.channel.is_open:
            self.channel.stop_consuming()
