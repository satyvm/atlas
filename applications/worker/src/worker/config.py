from pydantic_settings import BaseSettings


class Settings(BaseSettings):
    mysql_dsn: str
    redis_url: str = "redis://redis:6379/0"
    redis_password: str
    rabbitmq_url: str
    queue_name: str = "order-created"
    dlq_name: str = "order-created.dlq"
    dlx_name: str = "order-created.dlx"
    prefetch_count: int = 10
    max_retries: int = 3
    metrics_port: int = 8081
    log_level: str = "INFO"
    shutdown_timeout: float = 30.0

    model_config = {"env_prefix": "WORKER_"}
