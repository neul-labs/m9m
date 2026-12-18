output "cluster_name" {
  value = google_container_cluster.m9m.name
}

output "kubeconfig_command" {
  value = "gcloud container clusters get-credentials ${google_container_cluster.m9m.name} --region ${var.region} --project ${var.project_id}"
}

output "database_private_ip" {
  value = google_sql_database_instance.m9m.private_ip_address
}

output "namespace" {
  value = var.namespace
}

output "url" {
  value = var.ingress_host != "" ? "https://${var.ingress_host}" : null
}
