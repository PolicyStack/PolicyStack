{{- /* rhoai.validate fails the render on config the OpenShift AI API would reject or that breaks Red Hat's Kueue restrictions */ -}}
{{- define "rhoai.validate" -}}
{{- $components := list "dashboard" "workbenches" "aipipelines" "kserve" "ray" "trustyai" "modelregistry" "feastoperator" "mlflowoperator" "sparkoperator" }}
{{- range .components }}
{{- if eq (toString .) "kueue" }}{{ fail "stack.rhoai.config.components: kueue is set with stack.rhoai.config.kueue: true" }}{{ end }}
{{- if not (has . $components) }}{{ fail (printf "stack.rhoai.config.components: %v is not one of %s; the element keeps every other component Removed" . (join ", " $components)) }}{{ end }}
{{- end }}
{{- if ne (len .components) (len (uniq .components)) }}{{ fail "stack.rhoai.config.components: list each component once" }}{{ end }}
{{- if and (has "trustyai" .components) (not (has "kserve" .components)) }}{{ fail "stack.rhoai.config.components: trustyai needs kserve" }}{{ end }}
{{- if not (kindIs "bool" .kueue) }}{{ fail (printf "stack.rhoai.config.kueue: %v must be true or false" .kueue) }}{{ end }}
{{- if not .adminGroups }}{{ fail "stack.rhoai.config.adminGroups: list at least one group" }}{{ end }}
{{- range .adminGroups }}{{ if or (empty .) (eq (toString .) "system:authenticated") }}{{ fail "stack.rhoai.config.adminGroups: must not hold system:authenticated or an empty name" }}{{ end }}{{ end }}
{{- range .allowedGroups }}{{ if empty . }}{{ fail "stack.rhoai.config.allowedGroups: must not hold an empty name" }}{{ end }}{{ end }}
{{- if not (kindIs "bool" .defaultHardwareProfile) }}{{ fail (printf "stack.rhoai.config.defaultHardwareProfile: %v must be true or false" .defaultHardwareProfile) }}{{ end }}
{{- $queued := false }}
{{- range $n, $p := .hardwareProfiles }}
{{- if not (regexMatch `^[a-z0-9]([-a-z0-9]*[a-z0-9])?$` $n) }}{{ fail (printf "stack.rhoai.config.hardwareProfiles: %q must be a lowercase Kubernetes object name" $n) }}{{ end }}
{{- if eq $n "default-profile" }}{{ fail "stack.rhoai.config.hardwareProfiles: default-profile belongs to the operator; show or hide it with defaultHardwareProfile" }}{{ end }}
{{- $p = $p | default dict }}
{{- range keys $p }}{{ if not (has . (list "displayName" "resources" "localQueue" "nodeSelector" "tolerations" "enabled")) }}{{ fail (printf "stack.rhoai.config.hardwareProfiles.%s.%s: only displayName, resources, localQueue, nodeSelector, tolerations and enabled are read" $n .) }}{{ end }}{{ end }}
{{- if include "policy-library.enabled" $p | eq "true" }}
{{- if not $p.resources }}{{ fail (printf "stack.rhoai.config.hardwareProfiles.%s.resources: map at least one resource, such as cpu: {min: 1, default: 2, max: 4}" $n) }}{{ end }}
{{- range $res, $c := $p.resources }}
{{- if not (kindIs "map" $c) }}{{ fail (printf "stack.rhoai.config.hardwareProfiles.%s.resources.%s: must be {min, default, max}" $n $res) }}{{ end }}
{{- range keys $c }}{{ if not (has . (list "min" "default" "max")) }}{{ fail (printf "stack.rhoai.config.hardwareProfiles.%s.resources.%s.%s: only min, default and max are read" $n $res .) }}{{ end }}{{ end }}
{{- if not (and (hasKey $c "min") (hasKey $c "default")) }}{{ fail (printf "stack.rhoai.config.hardwareProfiles.%s.resources.%s: min and default are required" $n $res) }}{{ end }}
{{- end }}
{{- if and $p.localQueue (or $p.nodeSelector $p.tolerations) }}{{ fail (printf "stack.rhoai.config.hardwareProfiles.%s: localQueue and nodeSelector/tolerations are exclusive; a queue profile places workloads through its ResourceFlavor" $n) }}{{ end }}
{{- if and $p.localQueue (not $.kueue) }}{{ fail (printf "stack.rhoai.config.hardwareProfiles.%s.localQueue: needs stack.rhoai.config.kueue: true" $n) }}{{ end }}
{{- if $p.localQueue }}{{ $queued = true }}{{ end }}
{{- end }}
{{- end }}
{{- if and .kueue (has "dashboard" .components) (not $queued) }}{{ fail "stack.rhoai.config: with kueue, dashboard workloads in Kueue projects must use a hardware profile with a local queue. Add a hardwareProfiles entry with localQueue, such as default" }}{{ end }}
{{- end }}
