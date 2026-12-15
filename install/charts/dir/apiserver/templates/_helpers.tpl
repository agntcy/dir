{{/*
Expand the name of the chart.
*/}}
{{- define "chart.name" -}}
{{- default .Chart.Name .Values.nameOverride | trunc 63 | trimSuffix "-" }}
{{- end }}

{{/*
Create a default fully qualified app name.
We truncate at 63 chars because some Kubernetes name fields are limited to this (by the DNS naming spec).
If release name contains chart name it will be used as a full name.
*/}}
{{- define "chart.fullname" -}}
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

{{/*
Create chart name and version as used by the chart label.
*/}}
{{- define "chart.chart" -}}
{{- printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" | trunc 63 | trimSuffix "-" }}
{{- end }}

{{/*
Common labels
*/}}
{{- define "chart.labels" -}}
helm.sh/chart: {{ include "chart.chart" . }}
{{ include "chart.selectorLabels" . }}
{{- if .Chart.AppVersion }}
app.kubernetes.io/version: {{ .Chart.AppVersion | quote }}
{{- end }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
{{- end }}

{{/*
Selector labels
*/}}
{{- define "chart.selectorLabels" -}}
app.kubernetes.io/name: {{ include "chart.name" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end }}

{{/*
Create the name of the service account to use
*/}}
{{- define "chart.serviceAccountName" -}}
{{- if .Values.serviceAccount.create }}
{{- default (include "chart.fullname" .) .Values.serviceAccount.name }}
{{- else }}
{{- default "default" .Values.serviceAccount.name }}
{{- end }}
{{- end }}

{{/*
Generate cloud provider-specific annotations for routing service
*/}}
{{- define "chart.routingService.annotations" -}}
{{- $annotations := dict -}}
{{- if and .Values.routingService .Values.routingService.cloudProvider -}}
{{- if eq .Values.routingService.cloudProvider "aws" -}}
{{- $_ := set $annotations "service.beta.kubernetes.io/aws-load-balancer-type" "nlb" -}}
{{- $_ := set $annotations "service.beta.kubernetes.io/aws-load-balancer-scheme" "internet-facing" -}}
{{- $_ := set $annotations "service.beta.kubernetes.io/aws-load-balancer-cross-zone-load-balancing-enabled" "true" -}}
{{- if .Values.routingService.aws.nlbTargetType -}}
{{- $_ := set $annotations "service.beta.kubernetes.io/aws-load-balancer-nlb-target-type" .Values.routingService.aws.nlbTargetType -}}
{{- end -}}
{{- if .Values.routingService.aws.internal -}}
{{- $_ := set $annotations "service.beta.kubernetes.io/aws-load-balancer-internal" "true" -}}
{{- $_ := set $annotations "service.beta.kubernetes.io/aws-load-balancer-scheme" "internal" -}}
{{- end -}}
{{- else if eq .Values.routingService.cloudProvider "gcp" -}}
{{- $_ := set $annotations "cloud.google.com/load-balancer-type" "External" -}}
{{- if .Values.routingService.gcp.internal -}}
{{- $_ := set $annotations "cloud.google.com/load-balancer-type" "Internal" -}}
{{- end -}}
{{- if .Values.routingService.gcp.backendConfig -}}
{{- $_ := set $annotations "cloud.google.com/backend-config" .Values.routingService.gcp.backendConfig -}}
{{- end -}}
{{- else if eq .Values.routingService.cloudProvider "azure" -}}
{{- $_ := set $annotations "service.beta.kubernetes.io/azure-load-balancer-internal" "false" -}}
{{- if .Values.routingService.azure.internal -}}
{{- $_ := set $annotations "service.beta.kubernetes.io/azure-load-balancer-internal" "true" -}}
{{- end -}}
{{- if .Values.routingService.azure.resourceGroup -}}
{{- $_ := set $annotations "service.beta.kubernetes.io/azure-load-balancer-resource-group" .Values.routingService.azure.resourceGroup -}}
{{- end -}}
{{- end -}}
{{- end -}}
{{- /* Merge provider annotations with custom annotations (custom takes precedence) */ -}}
{{- if and .Values.routingService .Values.routingService.annotations -}}
{{- range $key, $value := .Values.routingService.annotations -}}
{{- $_ := set $annotations $key $value -}}
{{- end -}}
{{- end -}}
{{- if $annotations -}}
{{- toYaml $annotations -}}
{{- end -}}
{{- end -}}

{{/*
PostgreSQL credentials helpers.
Single source of truth based on configuration mode:
  - postgresql.enabled=true  → use postgresql.auth.* (subchart manages credentials)
  - externalSecrets.enabled  → credentials from Vault (no values needed here)
  - otherwise                → use secrets.postgresAuth.* (explicit credentials)

Note: Database connection config (host, port, database, ssl_mode) should be specified
directly in config.database.postgres - no helpers for those values.
*/}}

{{/*
Get PostgreSQL username.
*/}}
{{- define "chart.postgres.username" -}}
{{- if .Values.postgresql.enabled -}}
{{- .Values.postgresql.auth.username | default "dir" -}}
{{- else -}}
{{- .Values.secrets.postgresAuth.username | default "dir" -}}
{{- end -}}
{{- end -}}

{{/*
Get PostgreSQL password.
*/}}
{{- define "chart.postgres.password" -}}
{{- if .Values.postgresql.enabled -}}
{{- .Values.postgresql.auth.password | default (randAlphaNum 32) -}}
{{- else -}}
{{- .Values.secrets.postgresAuth.password | default (randAlphaNum 32) -}}
{{- end -}}
{{- end -}}

{{/*
Check if postgres credentials are configured.
Returns true when credentials will be available (from any source).
*/}}
{{- define "chart.postgres.credentialsConfigured" -}}
{{- if or .Values.postgresql.enabled (and .Values.externalSecrets.enabled .Values.externalSecrets.postgresAuth.enabled) .Values.secrets.postgresAuth.username .Values.secrets.postgresAuth.password -}}
true
{{- end -}}
{{- end -}}

{{/*
Get PostgreSQL host address.
Priority order:
  1. Explicit user configuration (config.database.postgres.host) - always respected
  2. Auto-detected internal PostgreSQL service (when postgresql.enabled=true and no explicit host)

This allows users to deploy the PostgreSQL subchart for convenience while still
being able to specify a custom external host if needed.
*/}}
{{- define "chart.postgres.host" -}}
{{- if .Values.config.database.postgres.host -}}
{{- .Values.config.database.postgres.host -}}
{{- else if .Values.postgresql.enabled -}}
{{- printf "%s-postgresql.%s.svc.cluster.local" .Release.Name .Release.Namespace -}}
{{- else -}}
localhost
{{- end -}}
{{- end -}}

{{/*
Create a name for the reconciler deployment.
Uses release name + "reconciler" (without the chart name "apiserver").
*/}}
{{/*
Container image reference: repository@digest when image.digest is set, as in
the Bitnami charts, otherwise repository:tag.
Call with (dict "image" <image values> "tag" <tag>).
*/}}
{{- define "chart.imageRef" -}}
{{- if .image.digest -}}
{{ .image.repository }}@{{ .image.digest }}
{{- else -}}
{{ .image.repository }}:{{ .tag }}
{{- end -}}
{{- end -}}

{{/*
SPIRE k8s:pod-image selector for a container image. SPIRE matches it against
the image and the ImageID Kubernetes reports; for an image pinned by digest the
ImageID is repository@digest, so the selector is too: from image.digest, or
from a tag written as tag@digest.
Call with (dict "image" <image values> "tag" <tag>).
*/}}
{{- define "chart.imageSelector" -}}
{{- if .image.digest -}}
{{ .image.repository }}@{{ .image.digest }}
{{- else if contains "@" .tag -}}
{{ .image.repository }}@{{ splitList "@" .tag | last }}
{{- else -}}
{{ .image.repository }}:{{ .tag }}
{{- end -}}
{{- end -}}

{{- define "chart.reconcilerName" -}}
{{- printf "%s-reconciler" .Release.Name | trunc 63 | trimSuffix "-" }}
{{- end -}}

{{/*
Get the apiserver gRPC address for use by the reconciler.
Priority order:
  1. Explicit user configuration (reconciler.config.server_address) - always respected
  2. Auto-detected in-cluster apiserver Service (same namespace)
*/}}
{{- define "chart.apiserver.grpcAddress" -}}
{{- if .Values.reconciler.config.server_address -}}
{{- .Values.reconciler.config.server_address -}}
{{- else -}}
{{- $port := .Values.config.listen_address | default "0.0.0.0:8888" | splitList ":" | last -}}
{{- printf "%s.%s.svc.cluster.local:%s" (include "chart.fullname" .) .Release.Namespace $port -}}
{{- end -}}
{{- end -}}

{{/*
Get the OCI registry address the apiserver dials.
Priority order:
  1. Explicit user configuration (config.store.oci.registry_address) - always respected
  2. Auto-detected internal Zot service (when zot.enabled=true and no explicit address)

To expose the bundled Zot through a public ingress, leave registry_address empty
(so internal traffic stays on the in-cluster service) and set
config.store.oci.advertised_registry_address to the public endpoint. Setting
registry_address to the public endpoint also works, but sends the apiserver's own
storage traffic out through the ingress and back.

Note: Uses (get .Values.zot "enabled") for nil-safe access since zot may not be defined.
*/}}
{{- define "chart.oci.registryAddress" -}}
{{- if .Values.config.store.oci.registry_address -}}
{{- .Values.config.store.oci.registry_address -}}
{{- else if and .Values.zot (get .Values.zot "enabled") -}}
{{- printf "%s-zot.%s.svc.cluster.local:5000" .Release.Name .Release.Namespace -}}
{{- end -}}
{{- end -}}

{{/*
Reproduce the OASF-SDK subchart's fullname so we can build its Service DNS name.
Mirrors the subchart's own oasf-sdk.fullname template, so the address handed to
the gateway matches the Service that actually gets created.

Note: the subchart values live under the hyphenated key .Values."oasf-sdk",
which is why every lookup here goes through index/get instead of dot notation.
*/}}
{{- define "chart.oasfSdk.fullname" -}}
{{- $values := (index .Values "oasf-sdk") | default dict -}}
{{- if get $values "fullnameOverride" -}}
{{- get $values "fullnameOverride" | trunc 63 | trimSuffix "-" -}}
{{- else -}}
{{- $name := get $values "nameOverride" | default "oasf-sdk" -}}
{{- if contains $name .Release.Name -}}
{{- .Release.Name | trunc 63 | trimSuffix "-" -}}
{{- else -}}
{{- printf "%s-%s" .Release.Name $name | trunc 63 | trimSuffix "-" -}}
{{- end -}}
{{- end -}}
{{- end -}}

{{/*
Get the gRPC address of the OASF taxonomy extractor server.
Priority order:
  1. Explicit user configuration (config.extractor.remote_addr) - always respected
  2. Auto-detected in-cluster OASF-SDK Service (when oasf-sdk.enabled=true)

Empty output means no remote extractor: the server falls back to its in-process
backend loaded from locally-provisioned assets.
*/}}
{{- define "chart.extractor.remoteAddr" -}}
{{- $extractor := get .Values.config "extractor" | default dict -}}
{{- $oasfSdk := (index .Values "oasf-sdk") | default dict -}}
{{- if get $extractor "remote_addr" -}}
{{- get $extractor "remote_addr" -}}
{{- else if get $oasfSdk "enabled" -}}
{{- $port := dig "service" "externalPort" 31234 $oasfSdk -}}
{{- printf "%s.%s.svc.cluster.local:%v" (include "chart.oasfSdk.fullname" .) .Release.Namespace $port -}}
{{- end -}}
{{- end -}}

{{/*
True when one or more file-based policies are declared in values.
*/}}
{{- define "chart.policies.enabled" -}}
{{- gt (len (.Values.policies | default dict)) 0 -}}
{{- end -}}

{{/*
Directory on the apiserver and reconciler pods where policy files are mounted.
*/}}
{{- define "chart.policies.dir" -}}
{{- dig "policy" "dir" "/etc/agntcy/dir/policies" (.Values.config | default dict) -}}
{{- end -}}

{{/*
Reject policies keys that are not valid Kubernetes ConfigMap keys / filenames.
*/}}
{{- define "chart.policies.validate" -}}
{{- range $name, $_ := (.Values.policies | default dict) }}
{{- if not (regexMatch "^[-._a-zA-Z0-9]+$" $name) }}
{{- fail (printf "policies key %q must be a filename matching [-._a-zA-Z0-9]+" $name) }}
{{- end }}
{{- end }}
{{- end -}}

{{/*
Get OCI repository name.
Returns user-configured value, or "dir" as default when using internal Zot.

Note: Uses (get .Values.zot "enabled") for nil-safe access since zot may not be defined.
*/}}
{{- define "chart.oci.repositoryName" -}}
{{- if .Values.config.store.oci.repository_name -}}
{{- .Values.config.store.oci.repository_name -}}
{{- else if and .Values.zot (get .Values.zot "enabled") -}}
dir
{{- end -}}
{{- end -}}
