import structlog
from prometheus_client import Counter, Gauge, Histogram, start_http_server

messages_consumed_total = Counter(
    "messages_consumed_total",
    "Total messages consumed",
    ["status"],
)

message_processing_seconds = Histogram(
    "message_processing_seconds",
    "Message processing duration in seconds",
    ["operation"],
)

messages_in_flight = Gauge(
    "messages_in_flight",
    "Number of messages currently being processed",
)

dlq_messages_total = Counter(
    "dlq_messages_total",
    "Total messages sent to dead letter queue",
)


def setup_telemetry(metrics_port: int, log_level: str = "INFO", *, start_server: bool = True):
    structlog.configure(
        processors=[
            structlog.contextvars.merge_contextvars,
            structlog.processors.add_log_level,
            structlog.processors.StackInfoRenderer(),
            structlog.dev.set_exc_info,
            structlog.processors.TimeStamper(fmt="iso"),
            structlog.processors.JSONRenderer(),
        ],
        wrapper_class=structlog.make_filtering_bound_logger(getattr(structlog.stdlib, log_level.upper(), 20)),
        context_class=dict,
        logger_factory=structlog.PrintLoggerFactory(),
        cache_logger_on_first_use=True,
    )

    if start_server:
        return start_http_server(metrics_port)
    return None
