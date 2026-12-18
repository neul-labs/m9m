output "cluster_name" {
  value = module.eks.cluster_name
}

output "kubeconfig_command" {
  value = "aws eks update-kubeconfig --region ${var.region} --name ${module.eks.cluster_name}"
}

output "database_endpoint" {
  value = aws_db_instance.m9m.address
}

output "namespace" {
  value = var.namespace
}

output "url" {
  value = var.ingress_host != "" ? "https://${var.ingress_host}" : null
}
