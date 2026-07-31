import json
import time
import uuid

import structlog

from worker.db import Database
from worker.telemetry import message_processing_seconds

logger = structlog.get_logger()


class OrderProcessor:
    def __init__(self, db: Database, worker_id: str = "worker-1"):
        self.db = db
        self.worker_id = worker_id

    def process_order(self, body: bytes) -> dict:
        start_time = time.time()
        job_id = str(uuid.uuid4())

        try:
            data = json.loads(body.decode("utf-8"))
            order_id = data.get("id")
            if not order_id:
                raise ValueError("Message body missing 'id' field")

            logger.info("order.processing", order_id=order_id, job_id=job_id)
            self.db.process_order_transaction(order_id, job_id, self.worker_id)

            duration = time.time() - start_time
            message_processing_seconds.labels(operation="process_order").observe(duration)

            logger.info("order.processed", order_id=order_id, duration=duration)
            return data

        except Exception as e:
            duration = time.time() - start_time
            logger.error("order.failed", order_id=locals().get("order_id"), error=str(e), duration=duration)

            if "order_id" in locals() and order_id:
                try:
                    self.db.mark_order_failed(order_id, job_id, self.worker_id, str(e))
                except Exception as db_err:
                    logger.error("Failed to mark order as FAILED", error=str(db_err))

            raise
