{{/*
The collect-<type>-logs ClusterRoles that the config (.) neither lists in collectorRoles nor needs
for forwardedLogTypes, as a JSON list.
*/}}
{{- define "loki.unlistedRoles" -}}
{{- $out := list }}
{{- range list "application" "infrastructure" "audit" }}
{{- $role := printf "collect-%s-logs" . }}
{{- if not (or (has $role $.collectorRoles) (has . $.forwardedLogTypes)) }}{{ $out = append $out $role }}{{ end }}
{{- end }}
{{- toJson $out }}
{{- end -}}
