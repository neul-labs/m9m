# m9m on AWS, GCP and Azure (Terraform)

Each directory is a self-contained root module that creates a Kubernetes
cluster and a managed PostgreSQL database, and then installs
`deploy/helm/m9m` with the Helm provider.

| dir      | cluster         | database                                   | default ingress class |
|----------|-----------------|--------------------------------------------|-----------------------|
| `aws/`   | EKS (managed node group) in a new VPC | RDS PostgreSQL 16              | `alb` (needs the AWS Load Balancer Controller) |
| `gcp/`   | GKE Autopilot in a new VPC            | Cloud SQL PostgreSQL 16 (private IP) | `gce` |
| `azure/` | AKS in a new VNet                     | PostgreSQL Flexible Server 16 (VNet-integrated) | `webapprouting.kubernetes.azure.com` |

These are **skeletons**. Review sizing, network ranges, HA, backups and state
storage (add a `backend` block) before using them for production.

## What they wire up

- A random database password, kept in Terraform state.
- A Kubernetes Secret `<name>-postgres-url` (key `url`, `sslmode=require`),
  which the chart gets as `postgres.existingSecret`.
- If `otel_headers` is set, a Secret `<name>-otel-headers` (key `headers`),
  which the chart gets as `otel.headersSecret`.
- A `helm_release` whose values follow the Neul deployment contract: `image`,
  `auth`, `postgres`, `otel`, `ingress`, `autoscaling`. Use `extra_values`
  (a list of YAML strings) for anything else, such as `serviceMonitor`,
  `license` or `extraEnv`.

## Usage

```bash
cd deploy/terraform/aws        # or gcp / azure
terraform init
terraform apply \
  -var ingress_host=m9m.example.com \
  -var otel_endpoint=http://lmstore.observability:4317 \
  -var 'otel_headers=authorization=Bearer <ingest key>'
# gcp also needs: -var project_id=<project>
$(terraform output -raw kubeconfig_command)
kubectl -n m9m get pods
```

Sign-in defaults to OIDC against `https://api.neullabs.com` with audience
`m9m-cloud`. For your own IdP:

```hcl
auth = {
  mode = "oidc"
  oidc = { issuer = "https://login.example.com", audience = "m9m", tenantClaim = "org" }
}
```

## TLS

- AWS: the ALB terminates TLS. Add
  `alb.ingress.kubernetes.io/certificate-arn` to `ingress_annotations`.
- GCP: add a `networking.gke.io/managed-certificates` annotation, or use
  cert-manager.
- Azure: the app routing add-on can use a Key Vault certificate. Otherwise use
  cert-manager.

## Validation

`terraform fmt -check -recursive` and `terraform init -backend=false &&
terraform validate` pass in each directory. Nothing here was planned or
applied against a real account.
