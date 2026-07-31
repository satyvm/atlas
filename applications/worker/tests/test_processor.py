import json

import pytest

from worker.processor import OrderProcessor


def test_process_order_success(mock_db):
    processor = OrderProcessor(db=mock_db, worker_id="test-worker")
    order_data = {"id": "order-123", "user_id": "user-456", "total": 99.99}
    body = json.dumps(order_data).encode("utf-8")

    result = processor.process_order(body)

    assert result["id"] == "order-123"
    mock_db.process_order_transaction.assert_called_once()
    assert mock_db.process_order_transaction.call_args.args[0] == "order-123"
    assert mock_db.process_order_transaction.call_args.args[2] == "test-worker"


def test_process_order_invalid_json(mock_db):
    processor = OrderProcessor(db=mock_db, worker_id="test-worker")
    body = b"invalid json"

    with pytest.raises(json.JSONDecodeError):
        processor.process_order(body)


def test_process_order_failure_handles_db_failed_status(mock_db):
    processor = OrderProcessor(db=mock_db, worker_id="test-worker")
    mock_db.process_order_transaction.side_effect = RuntimeError("DB write error")
    body = json.dumps({"id": "order-fail"}).encode("utf-8")

    with pytest.raises(RuntimeError, match="DB write error"):
        processor.process_order(body)

    mock_db.mark_order_failed.assert_called_once()
    assert mock_db.mark_order_failed.call_args.args[0] == "order-fail"
