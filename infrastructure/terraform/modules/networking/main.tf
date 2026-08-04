resource "google_compute_route" "private_egress" {
  project          = var.project_id
  name             = "${var.name}-internet-egress"
  network          = var.network_id
  dest_range       = "0.0.0.0/0"
  next_hop_gateway = "default-internet-gateway"
  priority         = 1000
}

resource "google_compute_router" "this" {
  project = var.project_id
  name    = "${var.name}-router"
  region  = var.region
  network = var.network_id
}

resource "google_compute_router_nat" "this" {
  project                            = var.project_id
  name                               = "${var.name}-nat"
  region                             = var.region
  router                             = google_compute_router.this.name
  nat_ip_allocate_option             = "AUTO_ONLY"
  source_subnetwork_ip_ranges_to_nat = "LIST_OF_SUBNETWORKS"
  min_ports_per_vm                   = 64

  subnetwork {
    name                     = var.subnet_name
    source_ip_ranges_to_nat  = ["PRIMARY_IP_RANGE", "LIST_OF_SECONDARY_IP_RANGES"]
    secondary_ip_range_names = ["${var.name}-pods", "${var.name}-services"]
  }

  log_config {
    enable = true
    filter = "ERRORS_ONLY"
  }

  depends_on = [google_compute_route.private_egress]
}

resource "google_compute_firewall" "internal" {
  project   = var.project_id
  name      = "${var.name}-allow-internal"
  network   = var.network_id
  direction = "INGRESS"
  priority  = 1000
  source_ranges = [
    var.subnet_cidr,
    "10.4.0.0/14",
    "10.8.0.0/20",
  ]

  allow {
    protocol = "all"
  }
}

resource "google_compute_firewall" "gke_master" {
  project       = var.project_id
  name          = "${var.name}-allow-gke-master"
  network       = var.network_id
  direction     = "INGRESS"
  priority      = 900
  source_ranges = ["172.16.0.0/28"]

  allow {
    protocol = "tcp"
    ports    = ["443", "10250"]
  }
}

resource "google_compute_firewall" "health_checks" {
  project       = var.project_id
  name          = "${var.name}-allow-health-checks"
  network       = var.network_id
  direction     = "INGRESS"
  priority      = 900
  source_ranges = ["130.211.0.0/22", "35.191.0.0/16"]
  allow {
    protocol = "tcp"
    ports    = ["80", "443", "8080"]
  }
}

resource "google_compute_security_policy" "atlas" {
  project     = var.project_id
  name        = "${var.name}-waf"
  description = "OWASP WAF and per-client rate limiting for Atlas ingress"
  type        = "CLOUD_ARMOR"

  rule {
    action      = "deny(403)"
    priority    = 1000
    description = "Block common SQL injection and cross-site scripting attacks"
    match {
      expr {
        expression = "evaluatePreconfiguredWaf('sqli-v33-stable') || evaluatePreconfiguredWaf('xss-v33-stable')"
      }
    }
  }

  rule {
    action      = "throttle"
    priority    = 2000
    description = "Limit each client IP to 1000 requests per minute"
    match {
      versioned_expr = "SRC_IPS_V1"
      config {
        src_ip_ranges = ["*"]
      }
    }
    rate_limit_options {
      conform_action = "allow"
      exceed_action  = "deny(429)"
      enforce_on_key = "IP"
      rate_limit_threshold {
        count        = 1000
        interval_sec = 60
      }
    }
  }

  dynamic "rule" {
    for_each = length(var.geo_blocked_regions) == 0 ? [] : [var.geo_blocked_regions]
    content {
      action      = "deny(403)"
      priority    = 3000
      description = "Optional geographic deny list"
      match {
        expr {
          expression = "origin.region_code in [${join(", ", [for region in rule.value : "'${region}'"])}]"
        }
      }
    }
  }

  rule {
    action   = "allow"
    priority = 2147483647
    match {
      versioned_expr = "SRC_IPS_V1"
      config {
        src_ip_ranges = ["*"]
      }
    }
    description = "Default allow; attach this policy through a GKE BackendConfig"
  }
}
