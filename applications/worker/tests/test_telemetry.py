from unittest.mock import patch

from worker.config import Settings
from worker.telemetry import setup_telemetry


def test_config_defaults():
    s = Settings(
        mysql_dsn="test-dsn",
        redis_password="test-pass",
        rabbitmq_url="amqp://test:test@localhost:5672/",
    )
    assert s.metrics_port == 8081
    assert s.prefetch_count == 10


def test_setup_telemetry():
    assert setup_telemetry(metrics_port=0, log_level="DEBUG", start_server=False) is None


@patch("worker.telemetry.start_http_server", return_value=("server", "thread"))
def test_setup_telemetry_starts_metrics_server(mock_start):
    assert setup_telemetry(metrics_port=8081) == ("server", "thread")
    mock_start.assert_called_once_with(8081)
