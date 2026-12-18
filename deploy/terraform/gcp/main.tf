# m9m on GCP: VPC + GKE Autopilot + Cloud SQL for PostgreSQL (private IP),
# then the m9m Helm chart. Skeleton: review sizing and backups before production.

provider "google" {
  project = var.project_id
  region  = var.region
}

locals {
  chart_path = coalesce(var.chart_path, "${path.module}/../../helm/m9m")
  labels     = merge({ "app-kubernetes-io-part-of" = "neul", "neul-product" = "m9m" }, var.labels)
}

resource "google_project_service" "apis" {
  for_each           = toset(["container.googleapis.com", "sqladmin.googleapis.com", "servicenetworking.googleapis.com"])
  service            = each.value
  disable_on_destroy = false
}

resource "google_compute_network" "vpc" {
  name                    = var.name
  auto_create_subnetworks = false
  depends_on              = [google_project_service.apis]
}

resource "google_compute_subnetwork" "nodes" {
  name                     = "${var.name}-nodes"
  network                  = google_compute_network.vpc.id
  region                   = var.region
  ip_cidr_range            = var.network_cidr
  private_ip_google_access = true

  secondary_ip_range {
    range_name    = "pods"
    ip_cidr_range = "10.48.0.0/14"
  }
  secondary_ip_range {
    range_name    = "services"
    ip_cidr_range = "10.52.0.0/20"
  }
}

# Private services access for Cloud SQL.
resource "google_compute_global_address" "sql_range" {
  name          = "${var.name}-sql"
  purpose       = "VPC_PEERING"
  address_type  = "INTERNAL"
  prefix_length = 20
  network       = google_compute_network.vpc.id
}

resource "google_service_networking_connection" "sql" {
  network                 = google_compute_network.vpc.id
  service                 = "servicenetworking.googleapis.com"
  reserved_peering_ranges = [google_compute_global_address.sql_range.name]
}

resource "google_container_cluster" "m9m" {
  name             = var.name
  location         = var.region
  enable_autopilot = true
  network          = google_compute_network.vpc.id
  subnetwork       = google_compute_subnetwork.nodes.id

  ip_allocation_policy {
    cluster_secondary_range_name  = "pods"
    services_secondary_range_name = "services"
  }

  resource_labels     = local.labels
  deletion_protection = true
}

# --- Cloud SQL ---------------------------------------------------------------------

resource "random_password" "db" {
  length  = 32
  special = false
}

resource "google_sql_database_instance" "m9m" {
  name             = var.name
  database_version = "POSTGRES_16"
  region           = var.region

  settings {
    tier              = var.db_tier
    availability_type = var.db_availability_type
    user_labels       = local.labels

    ip_configuration {
      ipv4_enabled    = false
      private_network = google_compute_network.vpc.id
      ssl_mode        = "ENCRYPTED_ONLY"
    }

    backup_configuration {
      enabled                        = true
      point_in_time_recovery_enabled = true
    }
  }

  deletion_protection = true
  depends_on          = [google_service_networking_connection.sql]
}

resource "google_sql_database" "m9m" {
  name     = "m9m"
  instance = google_sql_database_instance.m9m.name
}

resource "google_sql_user" "m9m" {
  name     = "m9m"
  instance = google_sql_database_instance.m9m.name
  password = random_password.db.result
}

# --- Kubernetes / Helm ------------------------------------------------------------

data "google_client_config" "this" {}

provider "kubernetes" {
  host                   = "https://${google_container_cluster.m9m.endpoint}"
  cluster_ca_certificate = base64decode(google_container_cluster.m9m.master_auth[0].cluster_ca_certificate)
  token                  = data.google_client_config.this.access_token
}

provider "helm" {
  kubernetes {
    host                   = "https://${google_container_cluster.m9m.endpoint}"
    cluster_ca_certificate = base64decode(google_container_cluster.m9m.master_auth[0].cluster_ca_certificate)
    token                  = data.google_client_config.this.access_token
  }
}

resource "kubernetes_namespace_v1" "m9m" {
  metadata { name = var.namespace }
}

resource "kubernetes_secret_v1" "postgres" {
  metadata {
    name      = "${var.name}-postgres-url"
    namespace = kubernetes_namespace_v1.m9m.metadata[0].name
  }
  data = {
    url = "postgres://m9m:${random_password.db.result}@${google_sql_database_instance.m9m.private_ip_address}:5432/${google_sql_database.m9m.name}?sslmode=require"
  }
}

resource "kubernetes_secret_v1" "otel" {
  count = var.otel_headers != "" ? 1 : 0
  metadata {
    name      = "${var.name}-otel-headers"
    namespace = kubernetes_namespace_v1.m9m.metadata[0].name
  }
  data = { headers = var.otel_headers }
}

resource "helm_release" "m9m" {
  name      = var.name
  namespace = kubernetes_namespace_v1.m9m.metadata[0].name
  chart     = local.chart_path

  values = concat([yamlencode({
    image    = { registry = var.image_registry, repository = "m9m", tag = var.image_tag }
    auth     = var.auth
    postgres = { bundled = false, existingSecret = kubernetes_secret_v1.postgres.metadata[0].name }
    otel = {
      endpoint      = var.otel_endpoint
      headersSecret = var.otel_headers != "" ? kubernetes_secret_v1.otel[0].metadata[0].name : ""
    }
    ingress = {
      enabled     = var.ingress_host != ""
      className   = var.ingress_class
      host        = var.ingress_host
      tls         = true
      annotations = var.ingress_annotations
    }
    autoscaling = var.autoscaling
  })], var.extra_values)

  depends_on = [google_sql_user.m9m]
}
