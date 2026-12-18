variable "name" {
  description = "Name prefix for every resource."
  type        = string
  default     = "m9m"
}

variable "project_id" {
  description = "GCP project ID."
  type        = string
}

variable "region" {
  type    = string
  default = "us-central1"
}

variable "network_cidr" {
  type    = string
  default = "10.40.0.0/20"
}

variable "db_tier" {
  type    = string
  default = "db-custom-2-7680"
}

variable "db_availability_type" {
  description = "ZONAL or REGIONAL."
  type        = string
  default     = "ZONAL"
}

variable "ingress_class" {
  type    = string
  default = "gce"
}

variable "ingress_annotations" {
  type    = map(string)
  default = {}
}

variable "labels" {
  type    = map(string)
  default = {}
}

variable "namespace" {
  type    = string
  default = "m9m"
}

variable "chart_path" {
  description = "Path to the m9m Helm chart (or a packaged .tgz)."
  type        = string
  default     = null
}

variable "image_registry" {
  type    = string
  default = "ghcr.io/neul-labs"
}

variable "image_tag" {
  description = "m9m image tag; empty uses the chart appVersion."
  type        = string
  default     = ""
}

variable "auth" {
  description = "Chart auth values (mode, oidc, apiKeys) per the Neul deploy contract."
  type = object({
    mode = optional(string, "oidc")
    oidc = optional(object({
      issuer      = optional(string, "https://api.neullabs.com")
      audience    = optional(string, "m9m-cloud")
      tenantClaim = optional(string, "org")
    }), {})
    apiKeys = optional(object({ existingSecret = optional(string, "") }), {})
  })
  default = {}
}

variable "otel_endpoint" {
  description = "LMStore OTLP endpoint; empty disables tracing."
  type        = string
  default     = ""
}

variable "otel_headers" {
  description = "OTLP headers, e.g. \"authorization=Bearer <ingest key>\". Stored in a Secret."
  type        = string
  default     = ""
  sensitive   = true
}

variable "ingress_host" {
  description = "Public host name; empty disables the Ingress."
  type        = string
  default     = ""
}

variable "hpa" {
  description = "Chart hpa.* values (the canonical name; the chart still accepts autoscaling.* as a deprecated alias)."
  type = object({
    enabled     = optional(bool, true)
    minReplicas = optional(number, 2)
    maxReplicas = optional(number, 10)
  })
  default = {}
}

variable "extra_values" {
  description = "Additional Helm values (YAML strings), merged after the generated ones."
  type        = list(string)
  default     = []
}
