from unittest.mock import MagicMock

import pytest

from worker.db import Database


def test_db_parse_dsn():
    db = Database.__new__(Database)

    # Standard pymysql url
    assert db._parse_dsn("mysql+pymysql://user:pass@localhost:3306/db") == "mysql+pymysql://user:pass@localhost:3306/db"

    # Go DSN format: user:pass@tcp(host:port)/db?parseTime=true
    go_dsn = "user:pass@tcp(mysql:3306)/atlas?parseTime=true"
    parsed = db._parse_dsn(go_dsn)
    assert parsed == "mysql+pymysql://user:pass@mysql:3306/atlas"

    special_dsn = "user:p@ss/word@tcp(mysql:3306)/atlas"
    assert db._parse_dsn(special_dsn) == "mysql+pymysql://user:p%40ss%2Fword@mysql:3306/atlas"


def test_update_order_status_success():
    db = Database.__new__(Database)
    mock_session = MagicMock()
    mock_result = MagicMock()
    mock_result.rowcount = 1
    mock_session.execute.return_value = mock_result
    db.SessionLocal = MagicMock(return_value=mock_session)

    success = db.update_order_status("order-1", "PROCESSED")
    assert success is True
    mock_session.commit.assert_called_once()
    mock_session.close.assert_called_once()


def test_update_order_status_exception():
    db = Database.__new__(Database)
    mock_session = MagicMock()
    mock_session.execute.side_effect = RuntimeError("DB error")
    db.SessionLocal = MagicMock(return_value=mock_session)

    with pytest.raises(RuntimeError, match="DB error"):
        db.update_order_status("order-1", "FAILED")
    mock_session.rollback.assert_called_once()
    mock_session.close.assert_called_once()


def test_record_job_status_success():
    db = Database.__new__(Database)
    mock_session = MagicMock()
    db.SessionLocal = MagicMock(return_value=mock_session)

    db.record_job_status("job-1", "order-1", "order_processing", "RUNNING", "worker-1")
    mock_session.commit.assert_called_once()
    mock_session.close.assert_called_once()


def test_record_job_status_exception():
    db = Database.__new__(Database)
    mock_session = MagicMock()
    mock_session.execute.side_effect = Exception("DB job error")
    db.SessionLocal = MagicMock(return_value=mock_session)

    db.record_job_status("job-1", "order-1", "order_processing", "RUNNING", "worker-1")
    mock_session.rollback.assert_called_once()
    mock_session.close.assert_called_once()


def test_process_order_transaction_success():
    db = Database.__new__(Database)
    mock_session = MagicMock()
    processable = MagicMock(rowcount=1)
    mock_session.execute.side_effect = [processable, MagicMock(), MagicMock(), MagicMock()]
    db.SessionLocal = MagicMock(return_value=mock_session)

    db.process_order_transaction("order-1", "job-1", "worker-1")

    assert mock_session.execute.call_count == 4
    mock_session.begin.assert_called_once()
    mock_session.close.assert_called_once()


def test_process_order_transaction_rejects_unprocessable_order():
    db = Database.__new__(Database)
    mock_session = MagicMock()
    mock_session.execute.return_value = MagicMock(rowcount=0)
    db.SessionLocal = MagicMock(return_value=mock_session)

    with pytest.raises(ValueError, match="missing or not processable"):
        db.process_order_transaction("order-1", "job-1", "worker-1")

    mock_session.rollback.assert_called_once()
    mock_session.close.assert_called_once()


def test_mark_order_failed():
    db = Database.__new__(Database)
    mock_session = MagicMock()
    db.SessionLocal = MagicMock(return_value=mock_session)

    db.mark_order_failed("order-1", "job-1", "worker-1", "boom")

    assert mock_session.execute.call_count == 2
    mock_session.begin.assert_called_once()
    mock_session.close.assert_called_once()
