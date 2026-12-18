# m9m on AWS: VPC + EKS + RDS PostgreSQL, then the m9m Helm chart.
# Skeleton: review sizing, networking and backups before production use.

provider "aws" {
  region = var.region
  default_tags { tags = merge({ "app.kubernetes.io/part-of" = "neul", "neul/product" = "m9m" }, var.tags) }
}

data "aws_availability_zones" "available" { state = "available" }

locals {
  azs        = slice(data.aws_availability_zones.available.names, 0, 3)
  chart_path = coalesce(var.chart_path, "${path.module}/../../helm/m9m")
}

module "vpc" {
  source  = "terraform-aws-modules/vpc/aws"
  version = "~> 5.13"

  name = var.name
  cidr = var.vpc_cidr
  azs  = local.azs

  private_subnets  = [for i, _ in local.azs : cidrsubnet(var.vpc_cidr, 4, i)]
  public_subnets   = [for i, _ in local.azs : cidrsubnet(var.vpc_cidr, 8, 48 + i)]
  database_subnets = [for i, _ in local.azs : cidrsubnet(var.vpc_cidr, 8, 64 + i)]

  enable_nat_gateway           = true
  single_nat_gateway           = true
  create_database_subnet_group = true

  public_subnet_tags  = { "kubernetes.io/role/elb" = 1 }
  private_subnet_tags = { "kubernetes.io/role/internal-elb" = 1 }
}

module "eks" {
  source  = "terraform-aws-modules/eks/aws"
  version = "~> 20.24"

  cluster_name                             = var.name
  cluster_version                          = var.kubernetes_version
  cluster_endpoint_public_access           = true
  enable_cluster_creator_admin_permissions = true

  vpc_id     = module.vpc.vpc_id
  subnet_ids = module.vpc.private_subnets

  eks_managed_node_groups = {
    default = {
      instance_types = var.node_instance_types
      min_size       = 1
      desired_size   = var.node_count
      max_size       = var.node_count * 3
    }
  }
}

# --- RDS PostgreSQL -----------------------------------------------------------

resource "random_password" "db" {
  length  = 32
  special = false
}

resource "aws_security_group" "db" {
  name_prefix = "${var.name}-db-"
  vpc_id      = module.vpc.vpc_id

  ingress {
    description     = "Postgres from EKS nodes"
    from_port       = 5432
    to_port         = 5432
    protocol        = "tcp"
    security_groups = [module.eks.node_security_group_id]
  }
}

resource "aws_db_instance" "m9m" {
  identifier             = var.name
  engine                 = "postgres"
  engine_version         = "16"
  instance_class         = var.db_instance_class
  allocated_storage      = var.db_allocated_storage
  storage_encrypted      = true
  db_name                = "m9m"
  username               = "m9m"
  password               = random_password.db.result
  db_subnet_group_name   = module.vpc.database_subnet_group_name
  vpc_security_group_ids = [aws_security_group.db.id]
  multi_az               = var.db_multi_az

  backup_retention_period   = 7
  deletion_protection       = true
  skip_final_snapshot       = false
  final_snapshot_identifier = "${var.name}-final"
}

# --- Kubernetes / Helm ------------------------------------------------------------

data "aws_eks_cluster_auth" "this" { name = module.eks.cluster_name }

provider "kubernetes" {
  host                   = module.eks.cluster_endpoint
  cluster_ca_certificate = base64decode(module.eks.cluster_certificate_authority_data)
  token                  = data.aws_eks_cluster_auth.this.token
}

provider "helm" {
  kubernetes {
    host                   = module.eks.cluster_endpoint
    cluster_ca_certificate = base64decode(module.eks.cluster_certificate_authority_data)
    token                  = data.aws_eks_cluster_auth.this.token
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
    url = "postgres://m9m:${random_password.db.result}@${aws_db_instance.m9m.address}:${aws_db_instance.m9m.port}/m9m?sslmode=require"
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

  depends_on = [module.eks]
}
