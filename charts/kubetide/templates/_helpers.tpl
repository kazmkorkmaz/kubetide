{{- define "kubetide.name" -}}
{{- default .Chart.Name .Values.nameOverride | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{- define "kubetide.fullname" -}}
{{- if .Values.fullnameOverride -}}
{{- .Values.fullnameOverride | trunc 63 | trimSuffix "-" -}}
{{- else -}}
{{- $name := default .Chart.Name .Values.nameOverride -}}
{{- if contains $name .Release.Name -}}
{{- .Release.Name | trunc 63 | trimSuffix "-" -}}
{{- else -}}
{{- printf "%s-%s" .Release.Name $name | trunc 63 | trimSuffix "-" -}}
{{- end -}}
{{- end -}}
{{- end -}}

{{- define "kubetide.labels" -}}
helm.sh/chart: {{ printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" }}
app.kubernetes.io/name: {{ include "kubetide.name" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
app.kubernetes.io/version: {{ .Chart.AppVersion | quote }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
{{- end -}}

{{/* selector labels: include with (dict "ctx" $ "component" "backend") */}}
{{- define "kubetide.selector" -}}
app.kubernetes.io/name: {{ include "kubetide.name" .ctx }}
app.kubernetes.io/instance: {{ .ctx.Release.Name }}
app.kubernetes.io/component: {{ .component }}
{{- end -}}

{{- define "kubetide.image" -}}
{{- $img := index .ctx.Values.image .which -}}
{{- $reg := .ctx.Values.image.registry -}}
{{- printf "%s%s:%s" (ternary "" (printf "%s/" $reg) (empty $reg)) $img.repository (default .ctx.Chart.AppVersion $img.tag) -}}
{{- end -}}

{{- define "kubetide.secretName" -}}
{{- default (printf "%s-secrets" (include "kubetide.fullname" .)) .Values.auth.existingSecret -}}
{{- end -}}

{{- define "kubetide.serviceAccountName" -}}
{{- if .Values.serviceAccount.create -}}
{{- default (include "kubetide.fullname" .) .Values.serviceAccount.name -}}
{{- else -}}
{{- default "default" .Values.serviceAccount.name -}}
{{- end -}}
{{- end -}}

{{/* postgres | external | sqlite */}}
{{- define "kubetide.dbMode" -}}
{{- if .Values.postgresql.enabled -}}postgres
{{- else if or .Values.externalDatabase.url .Values.externalDatabase.existingSecret -}}external
{{- else -}}sqlite
{{- end -}}
{{- end -}}

{{- define "kubetide.backendReplicas" -}}
{{- if eq (include "kubetide.dbMode" .) "sqlite" -}}1{{- else -}}{{ .Values.backend.replicas }}{{- end -}}
{{- end -}}

{{- define "kubetide.cacheURL" -}}
{{- if .Values.dragonfly.enabled -}}
{{- printf "redis://%s-dragonfly:6379/0" (include "kubetide.fullname" .) -}}
{{- else -}}
{{- .Values.externalCache.url -}}
{{- end -}}
{{- end -}}

{{- define "kubetide.publicURL" -}}
{{- if .Values.publicURL -}}
{{- .Values.publicURL | trimSuffix "/" -}}
{{- else if and .Values.ingress.enabled .Values.ingress.hosts -}}
{{- printf "%s://%s" (ternary "https" "http" (not (empty .Values.ingress.tls))) (index .Values.ingress.hosts 0).host -}}
{{- end -}}
{{- end -}}

{{/* Value of a generated secret: the configured one, else the one already stored, else random. */}}
{{- define "kubetide.secretValue" -}}
{{- $stored := (lookup "v1" "Secret" .ctx.Release.Namespace (printf "%s-secrets" (include "kubetide.fullname" .ctx))).data | default dict -}}
{{- if .value -}}
{{- .value | b64enc -}}
{{- else if hasKey $stored .key -}}
{{- index $stored .key -}}
{{- else -}}
{{- randAlphaNum 40 | b64enc -}}
{{- end -}}
{{- end -}}
