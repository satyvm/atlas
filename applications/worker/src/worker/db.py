import urllib.parse

import structlog
from sqlalchemy import create_engine, text
from sqlalchemy.orm import sessionmaker

logger = structlog.get_logger()


class Database:
    def __init__(self, dsn: str):
        # Convert Go DSN (user:pass@tcp(host:port)/db?parseTime=true) to SQLAlchemy URL if needed
        url = self._parse_dsn(dsn)
        self.engine = create_engine(
            url,
            pool_size=10,
            max_overflow=5,
            pool_recycle=300,
            pool_pre_ping=True,
        )
        self.SessionLocal = sessionmaker(bind=self.engine)

    def _parse_dsn(self, dsn: str) -> str:
        if dsn.startswith("mysql+pymysql://"):
            return dsn
        # Parse Go style DSN: user:pass@tcp(host:port)/db?opts
        if "@tcp(" in dsn:
            creds, rest = dsn.split("@tcp(", 1)
            host_port, db_opts = rest.split(")/")
            if "?" in db_opts:
                db_name, _ = db_opts.split("?", 1)
            else:
                db_name = db_opts
            username, password = creds.split(":", 1)
            encoded_username = urllib.parse.quote_plus(username)
            encoded_password = urllib.parse.quote_plus(password)
            return f"mysql+pymysql://{encoded_username}:{encoded_password}@{host_port}/{db_name}"
        return f"mysql+pymysql://{dsn}"

    def update_order_status(self, order_id: str, status: str) -> bool:
        session = self.SessionLocal()
        try:
            query = text("UPDATE orders SET status = :status, updated_at = NOW() WHERE id = :id")
            result = session.execute(query, {"status": status, "id": order_id})
            session.commit()
            return result.rowcount > 0
        except Exception as e:
            session.rollback()
            logger.error("Failed to update order status", order_id=order_id, status=status, error=str(e))
            raise
        finally:
            session.close()

    def process_order_transaction(self, order_id: str, job_id: str, worker_id: str) -> None:
        """Move an order to PROCESSED and record its job atomically."""
        session = self.SessionLocal()
        try:
            with session.begin():
                result = session.execute(
                    text(
                        "UPDATE orders SET status = 'PROCESSING', updated_at = NOW() "
                        "WHERE id = :id AND status IN ('PENDING', 'FAILED')"
                    ),
                    {"id": order_id},
                )
                if result.rowcount != 1:
                    raise ValueError(f"order {order_id} is missing or not processable")

                session.execute(
                    text(
                        """
                        INSERT INTO job_status
                            (id, order_id, job_type, status, worker_id, started_at)
                        VALUES
                            (:id, :order_id, 'order_processing', 'RUNNING', :worker_id, NOW())
                        """
                    ),
                    {"id": job_id, "order_id": order_id, "worker_id": worker_id},
                )

                session.execute(
                    text("UPDATE orders SET status = 'PROCESSED', updated_at = NOW() WHERE id = :id"),
                    {"id": order_id},
                )
                session.execute(
                    text("UPDATE job_status SET status = 'COMPLETED', completed_at = NOW() WHERE id = :id"),
                    {"id": job_id},
                )
        except Exception:
            session.rollback()
            raise
        finally:
            session.close()

    def mark_order_failed(self, order_id: str, job_id: str, worker_id: str, error_msg: str) -> None:
        """Persist failure state in a separate transaction after a processing rollback."""
        session = self.SessionLocal()
        try:
            with session.begin():
                session.execute(
                    text("UPDATE orders SET status = 'FAILED', updated_at = NOW() WHERE id = :id"),
                    {"id": order_id},
                )
                session.execute(
                    text(
                        """
                        INSERT INTO job_status
                            (id, order_id, job_type, status, worker_id, error_msg, started_at, completed_at)
                        VALUES
                            (:id, :order_id, 'order_processing', 'FAILED', :worker_id, :error_msg, NOW(), NOW())
                        ON DUPLICATE KEY UPDATE
                            status = 'FAILED', error_msg = :error_msg, completed_at = NOW()
                        """
                    ),
                    {
                        "id": job_id,
                        "order_id": order_id,
                        "worker_id": worker_id,
                        "error_msg": error_msg,
                    },
                )
        finally:
            session.close()

    def record_job_status(
        self, job_id: str, order_id: str, job_type: str, status: str, worker_id: str, error_msg: str | None = None
    ):
        session = self.SessionLocal()
        try:
            query = text("""
                INSERT INTO job_status (id, order_id, job_type, status, worker_id, error_msg, started_at, completed_at)
                VALUES (
                    :id, :order_id, :job_type, :status, :worker_id, :error_msg, NOW(),
                    CASE WHEN :status IN ('COMPLETED', 'FAILED') THEN NOW() ELSE NULL END
                )
                ON DUPLICATE KEY UPDATE
                    status = :status,
                    error_msg = :error_msg,
                    completed_at = CASE
                        WHEN :status IN ('COMPLETED', 'FAILED') THEN NOW()
                        ELSE completed_at
                    END
            """)
            session.execute(
                query,
                {
                    "id": job_id,
                    "order_id": order_id,
                    "job_type": job_type,
                    "status": status,
                    "worker_id": worker_id,
                    "error_msg": error_msg,
                },
            )
            session.commit()
        except Exception as e:
            session.rollback()
            logger.error("Failed to record job status", job_id=job_id, error=str(e))
        finally:
            session.close()
