# m9m on Azure: VNet + AKS + Azure Database for PostgreSQL Flexible Server
# (VNet-integrated), then the m9m Helm chart. Skeleton: review sizing, HA and
# backups before production use.

provider "azurerm" {
  features {}
}

locals {
  chart_path = coalesce(var.chart_path, "${path.module}/../../helm/m9m")
  tags       = merge({ "app.kubernetes.io/part-of" = "neul", "neul/product" = "m9m" }, var.tags)
}

resource "azurerm_resource_group" "m9m" {
  name     = "${var.name}-rg"
  location = var.location
  tags     = local.tags
}

resource "azurerm_virtual_network" "m9m" {
  name                = var.name
  location            = azurerm_resource_group.m9m.location
  resource_group_name = azurerm_resource_group.m9m.name
  address_space       = [var.vnet_cidr]
  tags                = local.tags
}

resource "azurerm_subnet" "aks" {
  name                 = "aks"
  resource_group_name  = azurerm_resource_group.m9m.name
  virtual_network_name = azurerm_virtual_network.m9m.name
  address_prefixes     = [cidrsubnet(var.vnet_cidr, 4, 0)]
}

resource "azurerm_subnet" "db" {
  name                 = "postgres"
  resource_group_name  = azurerm_resource_group.m9m.name
  virtual_network_name = azurerm_virtual_network.m9m.name
  address_prefixes     = [cidrsubnet(var.vnet_cidr, 8, 32)]
  service_endpoints    = ["Microsoft.Storage"]

  delegation {
    name = "postgres"
    service_delegation {
      name    = "Microsoft.DBforPostgreSQL/flexibleServers"
      actions = ["Microsoft.Network/virtualNetworks/subnets/join/action"]
    }
  }
}

resource "azurerm_kubernetes_cluster" "m9m" {
  name                = var.name
  location            = azurerm_resource_group.m9m.location
  resource_group_name = azurerm_resource_group.m9m.name
  dns_prefix          = var.name
  kubernetes_version  = var.kubernetes_version

  default_node_pool {
    name           = "default"
    vm_size        = var.node_vm_size
    node_count     = var.node_count
    vnet_subnet_id = azurerm_subnet.aks.id
  }

  identity { type = "SystemAssigned" }

  network_profile {
    network_plugin = "azure"
    service_cidr   = "10.41.0.0/16"
    dns_service_ip = "10.41.0.10"
  }

  web_app_routing { dns_zone_ids = [] }

  tags = local.tags
}

# --- PostgreSQL Flexible Server ----------------------------------------------------

resource "random_password" "db" {
  length  = 32
  special = false
}

resource "azurerm_private_dns_zone" "db" {
  name                = "${var.name}.postgres.database.azure.com"
  resource_group_name = azurerm_resource_group.m9m.name
}

resource "azurerm_private_dns_zone_virtual_network_link" "db" {
  name                  = "${var.name}-db"
  private_dns_zone_name = azurerm_private_dns_zone.db.name
  resource_group_name   = azurerm_resource_group.m9m.name
  virtual_network_id    = azurerm_virtual_network.m9m.id
}

resource "azurerm_postgresql_flexible_server" "m9m" {
  name                          = "${var.name}-pg"
  resource_group_name           = azurerm_resource_group.m9m.name
  location                      = azurerm_resource_group.m9m.location
  version                       = "16"
  sku_name                      = var.db_sku_name
  storage_mb                    = var.db_storage_mb
  delegated_subnet_id           = azurerm_subnet.db.id
  private_dns_zone_id           = azurerm_private_dns_zone.db.id
  public_network_access_enabled = false
  administrator_login           = "m9m"
  administrator_password        = random_password.db.result
  backup_retention_days         = 7
  tags                          = local.tags

  lifecycle {
    ignore_changes = [zone]
  }

  depends_on = [azurerm_private_dns_zone_virtual_network_link.db]
}

resource "azurerm_postgresql_flexible_server_database" "m9m" {
  name      = "m9m"
  server_id = azurerm_postgresql_flexible_server.m9m.id
}

# --- Kubernetes / Helm ------------------------------------------------------------

provider "kubernetes" {
  host                   = azurerm_kubernetes_cluster.m9m.kube_config[0].host
  client_certificate     = base64decode(azurerm_kubernetes_cluster.m9m.kube_config[0].client_certificate)
  client_key             = base64decode(azurerm_kubernetes_cluster.m9m.kube_config[0].client_key)
  cluster_ca_certificate = base64decode(azurerm_kubernetes_cluster.m9m.kube_config[0].cluster_ca_certificate)
}

provider "helm" {
  kubernetes {
    host                   = azurerm_kubernetes_cluster.m9m.kube_config[0].host
    client_certificate     = base64decode(azurerm_kubernetes_cluster.m9m.kube_config[0].client_certificate)
    client_key             = base64decode(azurerm_kubernetes_cluster.m9m.kube_config[0].client_key)
    cluster_ca_certificate = base64decode(azurerm_kubernetes_cluster.m9m.kube_config[0].cluster_ca_certificate)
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
    url = "postgres://m9m:${random_password.db.result}@${azurerm_postgresql_flexible_server.m9m.fqdn}:5432/${azurerm_postgresql_flexible_server_database.m9m.name}?sslmode=require"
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

  depends_on = [azurerm_postgresql_flexible_server_database.m9m]
}
