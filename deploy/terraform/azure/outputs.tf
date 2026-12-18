output "cluster_name" {
  value = azurerm_kubernetes_cluster.m9m.name
}

output "kubeconfig_command" {
  value = "az aks get-credentials --resource-group ${azurerm_resource_group.m9m.name} --name ${azurerm_kubernetes_cluster.m9m.name}"
}

output "database_fqdn" {
  value = azurerm_postgresql_flexible_server.m9m.fqdn
}

output "namespace" {
  value = var.namespace
}

output "url" {
  value = var.ingress_host != "" ? "https://${var.ingress_host}" : null
}
