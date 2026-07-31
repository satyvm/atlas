import signal

import structlog

from worker.config import Settings
from worker.consumer import RabbitConsumer
from worker.db import Database
from worker.processor import OrderProcessor
from worker.telemetry import setup_telemetry

logger = structlog.get_logger()


def main() -> int:
    settings = Settings()
    setup_telemetry(settings.metrics_port, settings.log_level)

    logger.info(
        "worker.started",
        metrics_port=settings.metrics_port,
        queue=settings.queue_name,
    )

    db = Database(settings.mysql_dsn)
    processor = OrderProcessor(db=db)
    consumer = RabbitConsumer(settings=settings, processor=processor)

    stopping = False

    def signal_handler(signum, frame):
        nonlocal stopping
        if stopping:
            return
        stopping = True
        sig_name = signal.Signals(signum).name
        logger.info("worker.stopping", signal=sig_name)
        consumer.request_stop()

    signal.signal(signal.SIGINT, signal_handler)
    signal.signal(signal.SIGTERM, signal_handler)

    try:
        consumer.start_consuming()
    except KeyboardInterrupt:
        signal_handler(signal.SIGINT, None)
    finally:
        consumer.stop(timeout=settings.shutdown_timeout)
        logger.info("worker.stopped")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
