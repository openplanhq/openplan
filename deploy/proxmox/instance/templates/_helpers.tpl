{{/*
The instance's name, checked: it goes into SQL, Secret data and host names.
*/}}
{{- define "instance.name" -}}
{{- $i := .Values.instance -}}
{{- if not (regexMatch "^[a-z][a-z0-9]{0,30}$" $i) -}}
{{- fail (printf "instance must be lowercase letters and digits, starting with a letter, at most 31 (got %q)" $i) -}}
{{- end -}}
{{- $i -}}
{{- end -}}

{{/*
The instance's host, openplan's ingress.host. The values that follow it are
checked here, so a mismatch fails the render instead of pointing one
instance at another's bucket, sign-in or namespace.
*/}}
{{- define "instance.host" -}}
{{- $i := include "instance.name" . -}}
{{- $host := required "openplan.ingress.host is required: the instance's host" .Values.openplan.ingress.host -}}
{{- $bucket := printf "openplan-%s" $i -}}
{{- if ne .Values.openplan.s3.bucket $bucket -}}
{{- fail (printf "openplan.s3.bucket must be %s (got %q)" $bucket .Values.openplan.s3.bucket) -}}
{{- end -}}
{{- $issuer := printf "https://%s/dex" $host -}}
{{- if ne .Values.openplan.oidc.issuerURL $issuer -}}
{{- fail (printf "openplan.oidc.issuerURL must be %s (got %q)" $issuer .Values.openplan.oidc.issuerURL) -}}
{{- end -}}
{{- if ne .Release.Namespace (printf "openplan-%s" $i) -}}
{{- fail (printf "the release must be in namespace openplan-%s (got %q)" $i .Release.Namespace) -}}
{{- end -}}
{{- $host -}}
{{- end -}}

{{- define "instance.labels" -}}
app.kubernetes.io/part-of: openplan
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end -}}
