#!/usr/bin/env python3
"""Deep health check for all Atlas services."""
import base64
import json
import os
import socket
import sys
import urllib.request

checks = {
    "nginx":      ("http", "localhost", 80, "/nginx-health"),
    "orders-api": ("http", "localhost", 80, "/api/v1/healthz"),
    "readiness":  ("http", "localhost", 80, "/api/v1/readyz"),
    "prometheus": ("http", "localhost", 9090, "/-/healthy"),
    "rabbitmq":   ("http", "localhost", 15672, "/api/health/checks/alarms"),
    "mysql":      ("tcp", "localhost", 3306, None),
    "redis":      ("tcp", "localhost", 6379, None),
}

def check_http(host, port, path, headers=None):
    url = f"http://{host}:{port}{path}"
    request_headers = {"User-Agent": "atlas-healthcheck"}
    request_headers.update(headers or {})
    req = urllib.request.Request(url, headers=request_headers)
    with urllib.request.urlopen(req, timeout=5) as resp:
        return resp.status == 200

def check_tcp(host, port):
    with socket.create_connection((host, port), timeout=5):
        return True

results = {}
for name, (proto, host, port, path) in checks.items():
    try:
        if proto == "http":
            headers = None
            if name == "rabbitmq":
                username = os.environ.get("RABBITMQ_DEFAULT_USER", "atlas")
                password = os.environ.get("RABBITMQ_DEFAULT_PASS")
                if not password:
                    raise RuntimeError("RABBITMQ_DEFAULT_PASS is required for the management health check")
                token = base64.b64encode(f"{username}:{password}".encode()).decode()
                headers = {"Authorization": f"Basic {token}"}
            ok = check_http(host, port, path, headers)
        else:
            ok = check_tcp(host, port)
        results[name] = "✓ healthy" if ok else "✗ unhealthy"
    except Exception as e:
        results[name] = f"✗ {e}"

print(json.dumps(results, indent=2))
sys.exit(0 if all("✓" in v for v in results.values()) else 1)
