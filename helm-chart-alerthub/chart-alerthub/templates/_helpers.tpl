{{/*
Sets extra deployment labels
*/}}
{{- define "deployment.labels" -}}
{{- $labels := dict -}}
{{- $chartName := toString .Chart.Name }}
{{- $chartVersion := toString .Chart.Version }}
{{- $labels = merge $labels (dict
  "helm.sh/chart" (printf "%s-%s" $chartName $chartVersion)
  "app.kubernetes.io/name" (include "project.name" .)
  "app.kubernetes.io/instance" .Release.Name
  "app.kubernetes.io/managed-by" .Release.Service
  "app.kubernetes.io/version" .Chart.AppVersion) }}
{{- if .Values.deployment.labels }}
  {{- $tp := typeOf .Values.deployment.labels }}
  {{- if eq $tp "string" }}
    {{- $labels = merge $labels (tpl .Values.deployment.labels . | fromYaml) }}
  {{- else }}
    {{- $labels = merge $labels .Values.deployment.labels }}
  {{- end }}
{{- end }}
{{- toYaml $labels -}}
{{- end -}}

{{/*
Sets extra deployment matchLabels
*/}}
{{- define "deployment.matchLabels" -}}
{{- $matchLabels := dict -}}
{{- $matchLabels = merge $matchLabels (dict
  "app.kubernetes.io/name" (include "project.name" .)
  "app.kubernetes.io/instance" .Release.Name
  "app.kubernetes.io/managed-by" .Release.Service) }}
{{- if .Values.deployment.labels }}
  {{- $tp := typeOf .Values.deployment.labels }}
  {{- if eq $tp "string" }}
    {{- $matchLabels = merge $matchLabels (tpl .Values.deployment.labels . | fromYaml) }}
  {{- else }}
    {{- $matchLabels = merge $matchLabels .Values.deployment.labels }}
  {{- end }}
{{- end }}
{{- toYaml $matchLabels }}
{{- end -}}

{{/*
Sets extra deployment annotations
*/}}
{{- define "deployment.annotations" -}}
  {{- if .Values.deployment.annotations }}
      annotations:
    {{- $tp := typeOf .Values.deployment.annotations }}
    {{- if eq $tp "string" }}
      {{- tpl .Values.deployment.annotations . | nindent 8 }}
    {{- else }}
      {{- toYaml .Values.deployment.annotations | nindent 8 }}
    {{- end }}
  {{- end }}
{{- end -}}

{{/*
Sets the container resources if the user has set any.
*/}}
{{- define "deployment.resources" -}}
  {{- if .Values.deployment.resources -}}
          resources:
{{ toYaml .Values.deployment.resources | indent 12}}
  {{ else }}
          resources:
            requests:
              memory: 256Mi
              cpu: 250m
            limits:
              memory: 256Mi
              cpu: 250m
  {{- end -}}
{{- end -}}


{{/*

*/}}
{{- define "ingress.name" -}}

  {{- $names := dict -}}
  {{ $ingress_name := print .Values.global.projectName "-api-alb" }}
  {{- range $ingress := .Values.deployment.ingress -}}
  {{- if $ingress.additionalNameTag }}
  {{ $ingress_name = print $.Values.global.projectName "-api-alb-" $ingress.additionalNameTag }}
  {{- end }}
  {{- if hasKey $names $ingress_name -}}
  {{- printf "Duplicate ingress name %s" $ingress_name | fail -}}
  {{- else -}}
  {{- $_ := set $names $ingress_name $ingress_name -}}
  {{- end -}}
  {{- end -}}
{{- end -}}

{{/*
Name of project
*/}}
{{- define "project.name" -}}
{{- $.Values.global.projectName -}}
{{- end -}}

{{/*
Postgres helpers
*/}}
{{- define "postgres.fullname" -}}
{{- if .Values.postgres.nameOverride -}}
{{- .Values.postgres.nameOverride -}}
{{- else -}}
{{- printf "%s-postgres" (include "project.name" .) -}}
{{- end -}}
{{- end -}}

{{- define "postgres.labels" -}}
{{- $labels := dict -}}
{{- $labels = merge $labels (dict
  "app.kubernetes.io/name" (include "postgres.fullname" .)
  "app.kubernetes.io/instance" .Release.Name
  "app.kubernetes.io/managed-by" .Release.Service
  "helm.sh/chart" (printf "%s-%s" .Chart.Name .Chart.Version)
  "app.kubernetes.io/version" .Chart.AppVersion) }}
{{- if .Values.postgres.labels }}
  {{- $tp := typeOf .Values.postgres.labels }}
  {{- if eq $tp "string" }}
    {{- $labels = merge $labels (tpl .Values.postgres.labels . | fromYaml) }}
  {{- else }}
    {{- $labels = merge $labels .Values.postgres.labels }}
  {{- end }}
{{- end }}
{{- toYaml $labels -}}
{{- end -}}

{{- define "postgres.matchLabels" -}}
{{- $matchLabels := dict -}}
{{- $matchLabels = merge $matchLabels (dict
  "app.kubernetes.io/name" (include "postgres.fullname" .)
  "app.kubernetes.io/instance" .Release.Name
  "app.kubernetes.io/managed-by" .Release.Service) }}
{{- if .Values.postgres.labels }}
  {{- $tp := typeOf .Values.postgres.labels }}
  {{- if eq $tp "string" }}
    {{- $matchLabels = merge $matchLabels (tpl .Values.postgres.labels . | fromYaml) }}
  {{- else }}
    {{- $matchLabels = merge $matchLabels .Values.postgres.labels }}
  {{- end }}
{{- end }}
{{- toYaml $matchLabels }}
{{- end -}}

{{- define "postgres.serviceLabels" -}}
{{- $labels := dict -}}
{{- $labels = merge $labels (dict
  "app.kubernetes.io/name" (include "postgres.fullname" .)
  "app.kubernetes.io/instance" .Release.Name
  "app.kubernetes.io/managed-by" .Release.Service
  "helm.sh/chart" (printf "%s-%s" .Chart.Name .Chart.Version)) }}
{{- if .Values.postgres.service.labels }}
  {{- $tp := typeOf .Values.postgres.service.labels }}
  {{- if eq $tp "string" }}
    {{- $labels = merge $labels (tpl .Values.postgres.service.labels . | fromYaml) }}
  {{- else }}
    {{- $labels = merge $labels .Values.postgres.service.labels }}
  {{- end }}
{{- end }}
{{- toYaml $labels -}}
{{- end -}}

{{- define "alerthub.generatedCredentialsSecretName" -}}
{{- if .Values.credentials.autoGenerate.secretName -}}
{{- .Values.credentials.autoGenerate.secretName -}}
{{- else -}}
{{- printf "%s-generated-credentials" (include "project.name" .) -}}
{{- end -}}
{{- end -}}

{{- define "alerthub.rdsDatabaseCredentialsSecretName" -}}
{{- $name := .Values.credentials.rds.databaseUrl.secretName | default "" -}}
{{- if $name -}}
{{- $name -}}
{{- else -}}
{{- printf "%s-rds-credentials" (.Chart.Name | default "alerthub") -}}
{{- end -}}
{{- end -}}




{{- define "alerthub.credentialsSecretConfig" -}}
{{- $config := dict
  "enabled" false
  "secretName" ""
  "secretKeys" (dict)
  "plainEnv" (dict)
  "databaseUrlEnv" "DATABASE_URL"
  "databaseUrlSecretKey" ""
  "databaseUrlValue" ""
-}}

{{- if .Values.credentials.autoGenerate.enabled -}}
  {{- $_ := set $config "enabled" true -}}
  {{- $_ := set $config "secretName" (include "alerthub.generatedCredentialsSecretName" .) -}}
  {{- $_ := set $config "secretKeys" (dict
      "POSTGRES_USER" "POSTGRES_USER"
      "POSTGRES_PASSWORD" "POSTGRES_PASSWORD"
      "POSTGRES_DB" "POSTGRES_DB"
      "AUTH_BASIC_USER" "AUTH_BASIC_USER"
      "AUTH_BASIC_PASS" "AUTH_BASIC_PASS"
    ) -}}
  {{- $_ := set $config "databaseUrlSecretKey" "DATABASE_URL" -}}

{{- else if .Values.credentials.rds.enabled -}}
  {{- $rds := .Values.credentials.rds -}}

  {{- if $rds.externalSecret.enabled -}}
    {{- $ext := $rds.externalSecret -}}
    {{- $conn := required "credentials.rds.externalSecret.connection is required when credentials.rds.externalSecret.enabled is true" $ext.connection -}}
    {{- $host := required "credentials.rds.externalSecret.connection.host is required when credentials.rds.externalSecret.enabled is true" $conn.host -}}
    {{- $port := default "5432" (toString (default "5432" $conn.port)) -}}
    {{- $db := default "postgres" $conn.database -}}

    {{- $_ := set $config "enabled" true -}}
    {{- $_ := set $config "secretName" (required "credentials.rds.externalSecret.name is required when credentials.rds.externalSecret.enabled is true" $ext.name) -}}

    {{- $uEnv := "ALERTHUB_DB_USERNAME" -}}
    {{- $pEnv := "ALERTHUB_DB_PASSWORD" -}}
    {{- $hEnv := "ALERTHUB_DB_HOST" -}}
    {{- $poEnv := "ALERTHUB_DB_PORT" -}}
    {{- $dEnv := "ALERTHUB_DB_NAME" -}}
    {{- $urlEnv := "DATABASE_URL" -}}

    {{- $_ := set $config "databaseUrlEnv" $urlEnv -}}

    {{- $_ := set $config "secretKeys" (dict
        $uEnv (default "username" $ext.usernameKey)
        $pEnv (default "password" $ext.passwordKey)
      ) -}}

    {{- $_ := set $config "plainEnv" (dict
        $hEnv $host
        $poEnv $port
        $dEnv $db
      ) -}}


    {{- $opts := default "" $conn.options -}}
    {{- $_ := set $config "databaseUrlValue" (printf "host=$(%s) port=$(%s) user=$(%s) password=$(%s) dbname=$(%s)%s"
        $hEnv $poEnv $uEnv $pEnv $dEnv
        (ternary (printf " %s" $opts) "" (ne $opts ""))
      ) -}}


  {{- else if $rds.databaseUrl.enabled -}}
    {{- $_ := set $config "enabled" true -}}
    {{- $_ := set $config "databaseUrlEnv" "DATABASE_URL" -}}
    {{- $_ := set $config "databaseUrlValue" (required "credentials.rds.databaseUrl.databaseUrl is required when credentials.rds.databaseUrl.enabled is true" $rds.databaseUrl.databaseUrl) -}}

  {{- else -}}
    {{- fail "Set either credentials.rds.externalSecret.enabled or credentials.rds.databaseUrl.enabled when credentials.rds.enabled is true" -}}
  {{- end -}}
{{- end -}}

{{- toYaml $config -}}
{{- end -}}


{{- define "alerthub.validateCredentialSources" -}}
{{- if and .Values.credentials.autoGenerate.enabled .Values.credentials.rds.enabled -}}
{{- fail "Only one of credentials.autoGenerate.enabled or credentials.rds.enabled can be enabled at the same time" -}}
{{- end -}}

{{- if .Values.credentials.rds.enabled -}}
  {{- $rds := .Values.credentials.rds -}}
  {{- $extEnabled := dig "externalSecret" "enabled" false $rds -}}
  {{- $urlEnabled := dig "databaseUrl" "enabled" false $rds -}}

  {{- if and $extEnabled $urlEnabled -}}
  {{- fail "credentials.rds.externalSecret.enabled cannot be used together with credentials.rds.databaseUrl.enabled" -}}
  {{- end -}}

  {{- if not (or $extEnabled $urlEnabled) -}}
  {{- fail "Set either credentials.rds.externalSecret.enabled or credentials.rds.databaseUrl.enabled when credentials.rds.enabled is true" -}}
  {{- end -}}

  {{- if $extEnabled -}}
    {{- $ext := $rds.externalSecret -}}
    {{- $_ := required "credentials.rds.externalSecret.name is required when credentials.rds.externalSecret.enabled is true" $ext.name -}}
    {{- $_ := required "credentials.rds.externalSecret.connection.host is required when credentials.rds.externalSecret.enabled is true" (dig "connection" "host" "" $ext) -}}
  {{- end -}}
{{- end -}}
{{- end -}}

