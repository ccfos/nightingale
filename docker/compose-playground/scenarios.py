"""The mock workload and the provisioning job share the same metric names."""

# Group, dashboard, target, alert threshold on the first series, and
# (panel title, metric, healthy value, incident value) for each panel.
SCENARIOS = {
    "cpu": (
        "Infrastructure",
        "Host metrics",
        "web-01",
        85,
        [
            ("CPU usage (%)", "cpu_usage_active", 28, 94),
            ("Memory usage (%)", "mem_used_percent", 48, 74),
            ("Load average (1m)", "system_load1", 1.2, 8),
            ("Disk usage (%)", "disk_used_percent", 54, 54),
        ],
    ),
    "container": (
        "Infrastructure",
        "Containers",
        "worker-01",
        80,
        [
            ("Container CPU (%)", "docker_container_cpu_usage_percent", 22, 88),
            ("Container memory (%)", "docker_container_mem_usage_percent", 38, 79),
            ("Running containers", "docker_n_containers_running", 8, 6),
            ("Stopped containers", "docker_n_containers_stopped", 0, 2),
        ],
    ),
    "mysql": (
        "Database",
        "MySQL overview",
        "db-01",
        10,
        [
            ("Slow queries (5m)", "playground_mysql_slow_queries_5m", 2, 16),
            ("Queries per second", "playground_mysql_qps", 850, 330),
            ("Connections", "mysql_global_status_threads_connected", 26, 89),
            ("Running threads", "mysql_global_status_threads_running", 4, 24),
        ],
    ),
    "http": (
        "Services",
        "HTTP checkout",
        "gateway-01",
        5,
        [
            ("HTTP 5xx (%)", "playground_http_5xx_percent", 0, 12),
            ("P95 latency (ms)", "playground_http_p95_ms", 103, 890),
            ("Requests per second", "playground_http_rps", 210, 460),
            ("Healthy backends", "playground_http_backends", 4, 3),
        ],
    ),
}
