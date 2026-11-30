{{/*
ACM condition, true unless the cluster is a hosted control plane guest. HyperShift owns a guest's
ClusterVersion and the lifecycle chart upgrades it from the hub, so every converter is inert there.
*/}}
{{- define "upgrade.standalone" -}}
ne (dig "status" "controlPlaneTopology" "" (lookup "config.openshift.io/v1" "Infrastructure" "" "cluster")) "External"
{{- end -}}

{{/*
ACM template lines for a conditional update (Recommended not True, so absent from availableUpdates).
Needs $status and $target. Sets $accept to config.acceptRisks, $unaccepted to the target's risks, as "name (url)", that
config.acceptRisks does not name, and $conditional to the target's release image once every risk is
named, else "". Empty acceptRisks leaves $conditional empty.
*/}}
{{- define "upgrade.conditional" -}}
{{ "{{" }}- $accept := list{{ range .Config.acceptRisks }} {{ . | quote }}{{ end }} {{ "}}" }}
{{ "{{" }}- $conditional := "" {{ "}}" }}
{{ "{{" }}- $unaccepted := list {{ "}}" }}
{{ "{{" }}- range $c := (index $status "conditionalUpdates" | default list) {{ "}}" }}
{{ "{{" }}-   $recommended := "" {{ "}}" }}
{{ "{{" }}-   range $k := (index $c "conditions" | default list) {{ "}}" }}{{ "{{" }}- if eq (index $k "type") "Recommended" {{ "}}" }}{{ "{{" }}- $recommended = (index $k "status") {{ "}}" }}{{ "{{" }}- end {{ "}}" }}{{ "{{" }}- end {{ "}}" }}
{{ "{{" }}-   $release := (index $c "release" | default dict) {{ "}}" }}
{{ "{{" }}-   if and (ne $recommended "True") (eq (index $release "version" | default "") $target) {{ "}}" }}
{{ "{{" }}-     $risks := (index $c "risks" | default list) {{ "}}" }}
{{ "{{" }}-     range $r := $risks {{ "}}" }}
{{ "{{" }}-       if not (has (index $r "name") $accept) {{ "}}" }}{{ "{{" }}- $unaccepted = append $unaccepted (printf "%s (%s)" (index $r "name") (index $r "url" | default "")) {{ "}}" }}{{ "{{" }}- end {{ "}}" }}
{{ "{{" }}-     end {{ "}}" }}
{{ "{{" }}-     if and $risks (not $unaccepted) {{ "}}" }}{{ "{{" }}- $conditional = (index $release "image" | default "") {{ "}}" }}{{ "{{" }}- end {{ "}}" }}
{{ "{{" }}-   end {{ "}}" }}
{{ "{{" }}- end {{ "}}" }}
{{- end -}}
