{{- define "m9m.name" -}}
{{- default .Chart.Name .Values.nameOverride | trunc 63 | trimSuffix "-" }}
{{- end }}

{{- define "m9m.fullname" -}}
{{- if .Values.fullnameOverride }}
{{- .Values.fullnameOverride | trunc 63 | trimSuffix "-" }}
{{- else }}
{{- $name := default .Chart.Name .Values.nameOverride }}
{{- if contains $name .Release.Name }}
{{- .Release.Name | trunc 63 | trimSuffix "-" }}
{{- else }}
{{- printf "%s-%s" .Release.Name $name | trunc 63 | trimSuffix "-" }}
{{- end }}
{{- end }}
{{- end }}

{{- define "m9m.labels" -}}
helm.sh/chart: {{ printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" }}
{{ include "m9m.selectorLabels" . }}
app.kubernetes.io/version: {{ .Chart.AppVersion | quote }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
app.kubernetes.io/part-of: neul
{{- end }}

{{- define "m9m.selectorLabels" -}}
app.kubernetes.io/name: {{ include "m9m.name" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
app.kubernetes.io/component: server
{{- end }}

{{- define "m9m.serviceAccountName" -}}
{{- if .Values.serviceAccount.create }}
{{- default (include "m9m.fullname" .) .Values.serviceAccount.name }}
{{- else }}
{{- default "default" .Values.serviceAccount.name }}
{{- end }}
{{- end }}

{{/* The effective HPA settings: `hpa` (canonical) with any keys from the
deprecated `autoscaling` alias laid over it. */}}
{{- define "m9m.hpa" -}}
{{- $alias := .Values.autoscaling | default dict -}}
{{- toYaml (merge (deepCopy $alias) (.Values.hpa | default dict)) -}}
{{- end }}

{{- define "m9m.image" -}}
{{- $tag := default .Chart.AppVersion .Values.image.tag -}}
{{- $registry := default .Values.image.registry ((.Values.airgap | default dict).imageRegistry) -}}
{{- if $registry -}}
{{- printf "%s/%s:%s" (trimSuffix "/" $registry) .Values.image.repository $tag -}}
{{- else -}}
{{- printf "%s:%s" .Values.image.repository $tag -}}
{{- end -}}
{{- end }}

{{- define "m9m.postgres.image" -}}
{{- $p := .Values.postgres.image -}}
{{- $registry := default $p.registry ((.Values.airgap | default dict).imageRegistry) -}}
{{- if $registry -}}
{{- printf "%s/%s:%s" (trimSuffix "/" $registry) $p.repository $p.tag -}}
{{- else -}}
{{- printf "%s:%s" $p.repository $p.tag -}}
{{- end -}}
{{- end }}

{{- define "m9m.postgres.fullname" -}}
{{- printf "%s-postgres" (include "m9m.fullname" .) | trunc 63 | trimSuffix "-" }}
{{- end }}

{{/* Secret holding the Postgres URL (key: url), or "" for SQLite. */}}
{{- define "m9m.postgres.urlSecret" -}}
{{- if .Values.postgres.existingSecret -}}
{{- .Values.postgres.existingSecret -}}
{{- else if .Values.postgres.bundled -}}
{{- include "m9m.postgres.fullname" . -}}
{{- end -}}
{{- end }}

{{- define "m9m.appSecret" -}}
{{- default (printf "%s-app" (include "m9m.fullname" .)) .Values.m9m.existingSecret -}}
{{- end }}

{{/* Reuse a value from an existing Secret so upgrades keep generated keys.
     Returns the base64 value. */}}
{{- define "m9m.secretValue" -}}
{{- $s := lookup "v1" "Secret" .ctx.Release.Namespace .name -}}
{{- if and $s $s.data (hasKey $s.data .key) -}}
{{- index $s.data .key -}}
{{- else -}}
{{- randAlphaNum 48 | b64enc -}}
{{- end -}}
{{- end }}

{{- define "m9m.validate" -}}
{{- $modes := list "oidc" "apiKey" "none" -}}
{{- if not (has .Values.auth.mode $modes) -}}
{{- fail (printf "auth.mode must be one of oidc, apiKey, none (got %q)" .Values.auth.mode) -}}
{{- end -}}
{{- if eq .Values.auth.mode "none" -}}
{{- fail "auth.mode=none is only allowed on loopback / dev; use oidc or apiKey in Kubernetes" -}}
{{- end -}}
{{- if and (eq .Values.auth.mode "oidc") (or (not .Values.auth.oidc.issuer) (not .Values.auth.oidc.audience)) -}}
{{- fail "auth.mode=oidc requires auth.oidc.issuer and auth.oidc.audience" -}}
{{- end -}}
{{- if and (eq .Values.auth.mode "apiKey") (not .Values.auth.apiKeys.existingSecret) -}}
{{- fail "auth.mode=apiKey requires auth.apiKeys.existingSecret" -}}
{{- end -}}
{{- if and (not (include "m9m.postgres.urlSecret" .)) (or (include "m9m.hpa" . | fromYaml).enabled (gt (int .Values.replicaCount) 1)) -}}
{{- fail "more than one replica needs Postgres: set postgres.existingSecret or postgres.bundled=true" -}}
{{- end -}}
{{- if and .Values.ingress.enabled (not .Values.ingress.host) -}}
{{- fail "ingress.enabled requires ingress.host" -}}
{{- end -}}
{{- end }}
