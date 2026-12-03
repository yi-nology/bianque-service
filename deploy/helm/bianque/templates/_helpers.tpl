{{- define "bianque.name" -}}
{{- default .Chart.Name .Values.nameOverride | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{- define "bianque.fullname" -}}
{{- default (printf "%s-%s" .Release.Name "bianque") .Values.fullnameOverride | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{- define "bianque.labels" -}}
app.kubernetes.io/name: {{ include "bianque.name" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
app.kubernetes.io/version: {{ .Chart.AppVersion | quote }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
{{- end -}}

{{- define "bianque.selectorLabels" -}}
app.kubernetes.io/name: {{ include "bianque.name" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end -}}

{{- define "bianque.secretName" -}}
{{ include "bianque.fullname" . }}-secret
{{- end -}}

{{- define "bianque.configName" -}}
{{ include "bianque.fullname" . }}-config
{{- end -}}
