import json
from unittest.mock import MagicMock, patch

from worker.consumer import RabbitConsumer


def test_consumer_idempotency_check(test_settings, mock_processor):
    consumer = RabbitConsumer(settings=test_settings, processor=mock_processor)
    consumer.redis_client = MagicMock()

    consumer.redis_client.set.return_value = True
    assert consumer.is_idempotent_duplicate("order-1") is False

    consumer.redis_client.set.return_value = False
    assert consumer.is_idempotent_duplicate("order-1") is True


def test_on_message_success(test_settings, mock_processor):
    consumer = RabbitConsumer(settings=test_settings, processor=mock_processor)
    consumer.redis_client = MagicMock()
    consumer.redis_client.set.return_value = True  # Not duplicate

    ch = MagicMock()
    method = MagicMock()
    method.delivery_tag = 42
    properties = MagicMock()
    properties.headers = {}
    properties.message_id = "msg-1"

    body = json.dumps({"id": "order-100", "user_id": "user-1"}).encode("utf-8")

    consumer.on_message(ch, method, properties, body)

    mock_processor.process_order.assert_called_once_with(body)
    consumer.redis_client.delete.assert_called_once_with("order:order-100")
    ch.basic_ack.assert_called_once_with(delivery_tag=42)


@patch("worker.consumer.time.sleep")
def test_on_message_retry(mock_sleep, test_settings, mock_processor):
    consumer = RabbitConsumer(settings=test_settings, processor=mock_processor)
    consumer.redis_client = MagicMock()
    consumer.redis_client.set.return_value = True

    mock_processor.process_order.side_effect = Exception("DB error")

    ch = MagicMock()
    method = MagicMock()
    method.delivery_tag = 42
    properties = MagicMock()
    properties.headers = {"x-retry-count": 0}
    properties.content_type = "application/json"
    properties.message_id = "msg-retry"

    body = json.dumps({"id": "order-101"}).encode("utf-8")

    consumer.on_message(ch, method, properties, body)

    ch.basic_publish.assert_called_once()
    retry_properties = ch.basic_publish.call_args.kwargs["properties"]
    assert retry_properties.headers["x-retry-count"] == 1
    ch.basic_ack.assert_called_once_with(delivery_tag=42)
    consumer.redis_client.delete.assert_called_once_with("order:order-101:processed")
    mock_sleep.assert_called_once_with(1)


def test_on_message_dlq(test_settings, mock_processor):
    consumer = RabbitConsumer(settings=test_settings, processor=mock_processor)
    consumer.redis_client = MagicMock()
    consumer.redis_client.set.return_value = True

    mock_processor.process_order.side_effect = Exception("Fatal error")

    ch = MagicMock()
    method = MagicMock()
    method.delivery_tag = 42
    properties = MagicMock()
    properties.headers = {"x-retry-count": 3}
    properties.message_id = "msg-dead"

    body = json.dumps({"id": "order-102"}).encode("utf-8")

    consumer.on_message(ch, method, properties, body)

    ch.basic_publish.assert_called_once()
    ch.basic_ack.assert_called_once_with(delivery_tag=42)


@patch("worker.consumer.pika")
def test_consumer_connect_and_stop(mock_pika, test_settings, mock_processor):
    mock_conn = MagicMock()
    mock_channel = MagicMock()
    mock_pika.BlockingConnection.return_value = mock_conn
    mock_conn.channel.return_value = mock_channel

    consumer = RabbitConsumer(settings=test_settings, processor=mock_processor)
    consumer.connect()

    assert consumer.connection == mock_conn
    assert consumer.channel == mock_channel
    mock_channel.basic_qos.assert_called_once_with(prefetch_count=test_settings.prefetch_count)

    consumer.stop()
    assert consumer._should_stop is True
    mock_channel.stop_consuming.assert_called_once()
    mock_conn.close.assert_called_once()
