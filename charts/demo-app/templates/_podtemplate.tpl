{{- /* Pod template shared by the Deployment and the Argo Rollouts Rollout. */ -}}
{{- define "neuroops.podTemplate" -}}
metadata:
  labels:
    {{- include "neuroops.labels" . | nindent 4 }}
spec:
  {{- with .Values.imagePullSecrets }}
  imagePullSecrets:
    {{- toYaml . | nindent 4 }}
  {{- end }}
  containers:
    - name: {{ include "neuroops.name" . }}
      image: "{{ .Values.image.repository }}:{{ .Values.image.tag }}"
      imagePullPolicy: {{ .Values.image.pullPolicy }}
      ports:
        - name: http
          containerPort: {{ .Values.containerPort }}
      env:
        - name: OTEL_SERVICE_NAME
          value: {{ include "neuroops.name" . }}
        - name: OOM_ENDPOINT_ENABLED
          value: {{ .Values.oomEndpoint.enabled | quote }}
        {{- if .Values.tracing.enabled }}
        - name: OTEL_EXPORTER_OTLP_ENDPOINT
          value: {{ .Values.tracing.otlpEndpoint | quote }}
        {{- end }}
        {{- with .Values.extraEnv }}
        {{- toYaml . | nindent 8 }}
        {{- end }}
      resources:
        {{- toYaml .Values.resources | nindent 8 }}
      livenessProbe:
        {{- toYaml .Values.livenessProbe | nindent 8 }}
      readinessProbe:
        {{- toYaml .Values.readinessProbe | nindent 8 }}
{{- end -}}
