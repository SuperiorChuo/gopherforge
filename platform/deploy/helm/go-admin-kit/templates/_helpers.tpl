{{- define "gak.name" -}}
{{- default .Chart.Name .Values.nameOverride | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{- define "gak.labels" -}}
app.kubernetes.io/name: {{ include "gak.name" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
app.kubernetes.io/version: {{ .Chart.AppVersion | quote }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
{{- end -}}

{{- define "gak.secretName" -}}
{{- if .Values.security.existingSecret -}}
{{- .Values.security.existingSecret -}}
{{- else -}}
{{- printf "%s-secrets" (include "gak.name" .) -}}
{{- end -}}
{{- end -}}

{{- define "gak.configMapName" -}}
{{- printf "%s-common-env" (include "gak.name" .) -}}
{{- end -}}

{{- define "gak.grpcTlsSecretName" -}}
{{- if .Values.security.grpcMtls.secretName -}}
{{- .Values.security.grpcMtls.secretName -}}
{{- else -}}
{{- printf "%s-grpc-mtls-tls" (include "gak.name" .) -}}
{{- end -}}
{{- end -}}

{{- define "gak.grpcTlsEnv" -}}
{{- if .Values.security.grpcMtls.enabled -}}
{{- $mount := trimSuffix "/" .Values.security.grpcMtls.mountPath -}}
- name: TLS_CERT_PATH
  value: {{ printf "%s/tls.crt" $mount | quote }}
- name: TLS_KEY_PATH
  value: {{ printf "%s/tls.key" $mount | quote }}
- name: TLS_CA_PATH
  value: {{ printf "%s/ca.crt" $mount | quote }}
{{- end -}}
{{- end -}}

{{- define "gak.grpcTlsVolumeMount" -}}
{{- if .Values.security.grpcMtls.enabled -}}
- name: grpc-mtls
  mountPath: {{ .Values.security.grpcMtls.mountPath | quote }}
  readOnly: true
{{- end -}}
{{- end -}}

{{- define "gak.grpcTlsVolume" -}}
{{- if .Values.security.grpcMtls.enabled -}}
- name: grpc-mtls
  secret:
    secretName: {{ include "gak.grpcTlsSecretName" . | quote }}
    defaultMode: 0440
{{- end -}}
{{- end -}}

{{/* Emit DB_USER / DB_PASSWORD / GAK_DB_SCOPE for a given domain (core|ai|notify|im|cc|bpm|ticket) */}}
{{- define "gak.domainDbEnv" -}}
{{- $root := .root -}}
{{- $domain := .domain -}}
{{- $secretName := include "gak.secretName" $root -}}
{{- if $root.Values.security.runtimeRoles.enabled -}}
{{- $cfg := index $root.Values.security.runtimeRoles.domains $domain -}}
- name: DB_USER
  value: {{ $cfg.user | quote }}
- name: DB_PASSWORD
  valueFrom:
    secretKeyRef:
      name: {{ $secretName }}
      key: {{ printf "%s_DB_PASSWORD" ($domain | upper) }}
- name: GAK_DB_SCOPE
  value: {{ $cfg.scope | quote }}
{{- else -}}
- name: DB_USER
  value: {{ $root.Values.security.runtimeRoles.adminUser | quote }}
- name: DB_PASSWORD
  valueFrom:
    secretKeyRef:
      name: {{ $secretName }}
      key: POSTGRES_PASSWORD
- name: GAK_DB_SCOPE
  value: "off"
{{- end -}}
{{- end -}}

{{/* Shared secret env references injected into every Go API container */}}
{{- define "gak.commonSecretEnv" -}}
{{- $secretName := include "gak.secretName" . -}}
- name: DB_NAME
  value: {{ .Values.externalInfra.postgres.database | quote }}
- name: REDIS_PASSWORD
  valueFrom:
    secretKeyRef:
      name: {{ $secretName }}
      key: REDIS_PASSWORD
- name: JWT_SECRET
  valueFrom:
    secretKeyRef:
      name: {{ $secretName }}
      key: JWT_SECRET
- name: INTERNAL_TOKEN
  valueFrom:
    secretKeyRef:
      name: {{ $secretName }}
      key: INTERNAL_TOKEN
- name: GRPC_INTERNAL_TOKEN
  valueFrom:
    secretKeyRef:
      name: {{ $secretName }}
      key: GRPC_INTERNAL_TOKEN
- name: NOTIFY_INTERNAL_TOKEN
  valueFrom:
    secretKeyRef:
      name: {{ $secretName }}
      key: NOTIFY_INTERNAL_TOKEN
- name: SYSTEM_INTERNAL_TOKEN
  valueFrom:
    secretKeyRef:
      name: {{ $secretName }}
      key: SYSTEM_INTERNAL_TOKEN
- name: BPM_INTERNAL_TOKEN
  valueFrom:
    secretKeyRef:
      name: {{ $secretName }}
      key: BPM_INTERNAL_TOKEN
- name: AI_INTERNAL_TOKEN
  valueFrom:
    secretKeyRef:
      name: {{ $secretName }}
      key: AI_INTERNAL_TOKEN
- name: CC_INTERNAL_TOKEN
  valueFrom:
    secretKeyRef:
      name: {{ $secretName }}
      key: CC_INTERNAL_TOKEN
- name: CC_WEBHOOK_SECRET
  valueFrom:
    secretKeyRef:
      name: {{ $secretName }}
      key: CC_WEBHOOK_SECRET
- name: ENCRYPTION_KEY
  valueFrom:
    secretKeyRef:
      name: {{ $secretName }}
      key: ENCRYPTION_KEY
- name: AUTH_SECRET_ENCRYPTION_KEY
  valueFrom:
    secretKeyRef:
      name: {{ $secretName }}
      key: AUTH_SECRET_ENCRYPTION_KEY
- name: WEBHOOK_ENCRYPTION_KEY
  valueFrom:
    secretKeyRef:
      name: {{ $secretName }}
      key: WEBHOOK_ENCRYPTION_KEY
- name: EDGE_CERT_ENCRYPTION_KEY
  valueFrom:
    secretKeyRef:
      name: {{ $secretName }}
      key: EDGE_CERT_ENCRYPTION_KEY
- name: UPLOAD_S3_ACCESS_KEY
  valueFrom:
    secretKeyRef:
      name: {{ $secretName }}
      key: UPLOAD_S3_ACCESS_KEY
- name: UPLOAD_S3_SECRET_KEY
  valueFrom:
    secretKeyRef:
      name: {{ $secretName }}
      key: UPLOAD_S3_SECRET_KEY
{{- end -}}
