{{- /* nfd.validate fails the render on config nfd-worker or the API server would misread */ -}}
{{- define "nfd.validate" -}}
{{- range .pciDeviceClasses }}
{{- if not (and (kindIs "string" .) (regexMatch `^[0-9a-f]{2}([0-9a-f]{2})?$` .)) }}{{ fail (printf "stack.nfd.config.pciDeviceClasses: %v must be a quoted class of 2 or 4 hex digits, such as \"03\" or \"0200\"" .) }}{{ end }}
{{- end }}
{{- range .pciLabelFields }}
{{- if not (has . (list "class" "vendor" "device" "subsystem_vendor" "subsystem_device")) }}{{ fail (printf "stack.nfd.config.pciLabelFields: %v must be class, vendor, device, subsystem_vendor or subsystem_device" .) }}{{ end }}
{{- end }}
{{- range $name, $r := .rules }}
{{- if not (regexMatch `^[a-z0-9]([-a-z0-9]*[a-z0-9])?(\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)*$` $name) }}{{ fail (printf "stack.nfd.config.rules: %q must be a lowercase Kubernetes object name" $name) }}{{ end }}
{{- if not (kindIs "map" $r) }}{{ fail (printf "stack.nfd.config.rules.%s must be a map of rule fields, such as labels and matchFeatures" $name) }}{{ end }}
{{- end }}
{{- end }}
