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
{{- $_ := required "openplan.image.tag is required: the commit's image tag" .Values.openplan.image.tag -}}
{{- if .Values.preview -}}
{{- /* A preview's cleanup hook drops its data, so prod must never be one. */ -}}
{{- if not (regexMatch "^pr[0-9]+$" $i) -}}
{{- fail (printf "a preview is named pr<N> (got %q)" $i) -}}
{{- end -}}
{{- /* Two previews on one host would shadow each other's sign-in. */ -}}
{{- if not (hasPrefix (printf "%s." $i) $host) -}}
{{- fail (printf "a preview's host starts with %s. (got %q)" $i $host) -}}
{{- end -}}
{{- end -}}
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

{{/*
Dex's config: in its ConfigMap, and hashed into its pod so an edit restarts it.
*/}}
{{- define "instance.dexConfig" -}}
{{- $i := include "instance.name" . -}}
{{- $host := include "instance.host" . -}}
issuer: https://{{ $host }}/dex

storage:
  type: postgres
  config:
    host: postgres-rw.postgres.svc.cluster.local
    port: 5432
    database: dex_{{ $i }}
    user: $DEX_DB_USER
    password: $DEX_DB_PASSWORD
    ssl:
      mode: require

web:
  http: 0.0.0.0:5556

telemetry:
  http: 0.0.0.0:5558

oauth2:
  responseTypes: ["code"]
  skipApprovalScreen: true

staticClients:
  - id: openplan-api
    name: openplan
    secretEnv: OIDC_CLIENT_SECRET
    redirectURIs:
      - https://{{ $host }}/v1/auth/callback

enablePasswordDB: true

# One admin. The userID is compose's, so its OIDC sub is the same
# constant api.rootSubject in every instance. Dex doesn't expand env in
# hash, so the bcrypt hash comes through hashFromEnv; the setup Job made
# it from the instance's password in openplan-instance: the shared admin
# password when there is one, else a random one.
staticPasswords:
  - email: admin@openplan.local
    hashFromEnv: DEX_ADMIN_HASH
    username: admin
    name: openplan admin
    userID: 7c4b2f0e-3d1a-4e8b-9f6c-2a5d8e1b0c47
{{- if .Values.preview }}
  # Only in a preview, with the same password: someone nobody gave a role, to
  # see what they see (#1007).
  - email: member@openplan.local
    hashFromEnv: DEX_ADMIN_HASH
    username: member
    name: openplan member
    userID: e4208148-b8ee-4dee-8afa-6d433724d5a9
{{- end }}
{{- with .Values.github.clientID }}

# Sign in with GitHub (#956), next to the password: Dex then asks which.
# The id is part of every GitHub user's sub, so it never changes: renaming it
# strips their grants and root. No orgs: an account without a grant sees
# nothing, and the tailnet decides who reaches Dex. The sub keeps GitHub's
# numeric user ID (useLoginAsID unset), which survives a login rename. One
# OAuth app serves prod and every preview: its callback, on live.openplan.run,
# matches their subdomains by GitHub's wildcard matching.
connectors:
  - type: github
    id: github
    name: GitHub
    config:
      clientID: {{ . | quote }}
      clientSecret: $GITHUB_CLIENT_SECRET
      redirectURI: https://{{ $host }}/dex/callback
{{- end }}
{{- end -}}

{{/*
What the setup and cleanup Jobs share: they run in openplan-provisioning,
where the provisioning template keeps the shared Postgres's and MinIO's admin
credentials and the service account that may write each instance's Secret.
Every step works in one emptyDir, /work.
*/}}
{{- define "instance.jobEnv" -}}
- name: INSTANCE
  value: {{ include "instance.name" . | quote }}
- name: WORK
  value: /work
{{- end -}}

{{- define "instance.postgresEnv" -}}
- name: PGHOST
  valueFrom:
    secretKeyRef: {name: postgres-provisioner, key: host}
- name: PGUSER
  valueFrom:
    secretKeyRef: {name: postgres-provisioner, key: username}
- name: PGPASSWORD
  valueFrom:
    secretKeyRef: {name: postgres-provisioner, key: password}
# The provisioner's own database: CloudNativePG lets no other role connect
# to postgres.
- name: PGDATABASE
  value: provisioner
- name: PGSSLMODE
  value: require
{{- end -}}

{{- define "instance.minioEnv" -}}
- name: MINIO_USER
  valueFrom:
    secretKeyRef: {name: minio-root, key: user}
- name: MINIO_PASSWORD
  valueFrom:
    secretKeyRef: {name: minio-root, key: password}
- name: MINIO_ENDPOINT
  valueFrom:
    secretKeyRef: {name: minio-root, key: endpoint}
{{- end -}}

{{/*
mc's image has no shell, so it copies its own binary into /work for the
steps that need one.
*/}}
{{- define "instance.mcCopy" -}}
- name: mc
  image: cgr.dev/chainguard/minio-client@sha256:72f9978d415ea8294d78051fb3aee2fd258d449237633f77f100b5367bb5225d
  args: ["cp", "--preserve", "/usr/bin/mc", "/work/mc"]
  volumeMounts:
    - {name: work, mountPath: /work}
{{- end -}}
