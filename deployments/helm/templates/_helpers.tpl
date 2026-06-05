{{/*
Expand the chart name.
*/}}
{{- define "diorama.name" -}}
{{- default .Chart.Name .Values.nameOverride | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{/*
Create a default fully qualified app name.
*/}}
{{- define "diorama.fullname" -}}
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

{{/*
Chart label.
*/}}
{{- define "diorama.chart" -}}
{{- printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{/*
Common labels.
*/}}
{{- define "diorama.labels" -}}
helm.sh/chart: {{ include "diorama.chart" . }}
app.kubernetes.io/name: {{ include "diorama.name" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
app.kubernetes.io/version: {{ .Chart.AppVersion | quote }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
{{- end -}}

{{/*
Selector labels.
*/}}
{{- define "diorama.selectorLabels" -}}
app.kubernetes.io/name: {{ include "diorama.name" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end -}}

{{/*
Service account name.
*/}}
{{- define "diorama.serviceAccountName" -}}
{{- if .Values.serviceAccount.create -}}
{{- default (include "diorama.fullname" .) .Values.serviceAccount.name -}}
{{- else -}}
{{- default "default" .Values.serviceAccount.name -}}
{{- end -}}
{{- end -}}

{{/*
Effective MQTT broker URL.
*/}}
{{- define "diorama.mqttBrokerURL" -}}
{{- if and .Values.emqx.enabled (eq .Values.mqtt.brokerUrl "tcp://emqx:1883") -}}
{{- printf "tcp://%s-emqx:%v" (include "diorama.fullname" .) .Values.emqx.service.mqttPort -}}
{{- else -}}
{{- .Values.mqtt.brokerUrl -}}
{{- end -}}
{{- end -}}
