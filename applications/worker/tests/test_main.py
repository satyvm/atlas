from unittest.mock import MagicMock, patch

from worker.__main__ import main


@patch("worker.consumer.pika")
@patch("worker.consumer.redis")
@patch("worker.db.create_engine")
def test_main_startup(mock_engine, mock_redis, mock_pika, test_settings):
    mock_conn = MagicMock()
    mock_channel = MagicMock()
    mock_pika.BlockingConnection.return_value = mock_conn
    mock_conn.channel.return_value = mock_channel

    mock_consumer = MagicMock()
    mock_consumer.start_consuming.side_effect = KeyboardInterrupt

    with (
        patch("worker.__main__.RabbitConsumer", return_value=mock_consumer),
        patch("worker.__main__.setup_telemetry"),
        patch("worker.__main__.Settings", return_value=test_settings),
    ):
        assert main() == 0
    mock_consumer.stop.assert_called_once()
