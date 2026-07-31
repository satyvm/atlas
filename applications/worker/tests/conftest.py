from unittest.mock import MagicMock

import pytest

from worker.config import Settings
from worker.processor import OrderProcessor


@pytest.fixture
def mock_db():
    db = MagicMock()
    db.process_order_transaction.return_value = None
    db.mark_order_failed.return_value = None
    return db


@pytest.fixture
def mock_processor():
    processor = MagicMock(spec=OrderProcessor)
    processor.process_order.return_value = {"id": "order-123"}
    return processor


@pytest.fixture
def test_settings():
    return Settings(
        mysql_dsn="mysql+pymysql://user:pass@localhost:3306/testdb",
        redis_url="redis://localhost:6379/0",
        redis_password="test",
        rabbitmq_url="amqp://user:pass@localhost:5672/",
    )
