{{- /* nvidia-gpu.validate fails the render on config the operator or device plugin would misread */ -}}
{{- define "nvidia-gpu.validate" -}}
{{- if not (has .migStrategy (list "single" "mixed" "none")) }}{{ fail (printf "stack.nvidiaGpu.config.migStrategy: %q must be single, mixed or none" .migStrategy) }}{{ end }}
{{- range $name, $replicas := .timeSlicing }}
{{- if not (regexMatch `^[-._a-zA-Z0-9]+$` $name) }}{{ fail (printf "stack.nvidiaGpu.config.timeSlicing: %q must be letters, digits, '-', '_' or '.': it is a ConfigMap key and a node label value" $name) }}{{ end }}
{{- if not (and (or (kindIs "int" $replicas) (kindIs "int64" $replicas) (kindIs "float64" $replicas)) (eq (float64 $replicas) (floor $replicas)) (ge (int $replicas) 2)) }}{{ fail (printf "stack.nvidiaGpu.config.timeSlicing.%s: %v must be a whole number of 2 or more" $name $replicas) }}{{ end }}
{{- end }}
{{- with .driverVersion }}
{{- if not (regexMatch `^[0-9]+(\.[0-9]+)+$` (toString .)) }}{{ fail (printf "stack.nvidiaGpu.config.driverVersion: %q must be a quoted driver version, such as \"595.91.07\"" (toString .)) }}{{ end }}
{{- end }}
{{- with .timeSlicingDefault }}
{{- if not (hasKey ($.timeSlicing | default dict) .) }}{{ fail (printf "stack.nvidiaGpu.config.timeSlicingDefault: %q is not a timeSlicing profile" .) }}{{ end }}
{{- end }}
{{- end }}
