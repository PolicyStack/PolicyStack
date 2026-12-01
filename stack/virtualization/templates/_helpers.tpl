{{- /* virtualization.validate fails the render on config the HyperConverged CRD or webhook would reject or misread */ -}}
{{- define "virtualization.validate" -}}
{{- $lm := .liveMigration | default dict }}
{{- $wu := .workloadUpdate | default dict }}
{{- range $k, $allowed := dict "liveMigration" (list "parallelMigrationsPerCluster" "parallelOutboundMigrationsPerNode" "completionTimeoutPerGiB" "progressTimeout" "allowPostCopy" "bandwidthPerMigration" "network") "workloadUpdate" (list "methods" "batchEvictionSize" "batchEvictionInterval") "infra" (list "nodeSelector" "tolerations") "workloads" (list "nodeSelector" "tolerations") }}
{{- range keys (index $ $k | default dict) }}{{ if not (has . $allowed) }}{{ fail (printf "stack.virtualization.config.%s.%s: only %s are read" $k . (join ", " $allowed)) }}{{ end }}{{ end }}
{{- end }}
{{- range $k, $p := dict
  "liveMigration.parallelMigrationsPerCluster" (list $lm.parallelMigrationsPerCluster 1)
  "liveMigration.parallelOutboundMigrationsPerNode" (list $lm.parallelOutboundMigrationsPerNode 1)
  "liveMigration.completionTimeoutPerGiB" (list $lm.completionTimeoutPerGiB 1)
  "liveMigration.progressTimeout" (list $lm.progressTimeout 1)
  "memoryOvercommitPercentage" (list .memoryOvercommitPercentage 10)
  "cpuAllocationRatio" (list .cpuAllocationRatio 1)
  "workloadUpdate.batchEvictionSize" (list $wu.batchEvictionSize 1) }}
{{- $v := index $p 0 }}
{{- if not (and (or (kindIs "int" $v) (kindIs "int64" $v) (kindIs "float64" $v)) (eq (float64 $v) (floor $v)) (ge (int64 $v) (int64 (index $p 1)))) }}{{ fail (printf "stack.virtualization.config.%s: %v must be a whole number of %d or more" $k $v (index $p 1)) }}{{ end }}
{{- end }}
{{- if not (kindIs "bool" $lm.allowPostCopy) }}{{ fail (printf "stack.virtualization.config.liveMigration.allowPostCopy: %v must be true or false" $lm.allowPostCopy) }}{{ end }}
{{- with $lm.bandwidthPerMigration }}
{{- if not (and (kindIs "string" .) (regexMatch `^[0-9]+(\.[0-9]+)?(m|k|M|G|T|P|E|Ki|Mi|Gi|Ti|Pi|Ei)?$` .)) }}{{ fail (printf "stack.virtualization.config.liveMigration.bandwidthPerMigration: %v must be a quoted quantity, such as \"2048Mi\"" .) }}{{ end }}
{{- end }}
{{- with $lm.network }}
{{- if not (and (kindIs "string" .) (regexMatch `^[a-z0-9]([-a-z0-9]*[a-z0-9])?(\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)*$` .)) }}{{ fail (printf "stack.virtualization.config.liveMigration.network: %v must be the name of a NetworkAttachmentDefinition in openshift-cnv" .) }}{{ end }}
{{- end }}
{{- with .evictionStrategy }}
{{- if not (has . (list "None" "LiveMigrate" "LiveMigrateIfPossible")) }}{{ fail (printf "stack.virtualization.config.evictionStrategy: %v must be None, LiveMigrate or LiveMigrateIfPossible" .) }}{{ end }}
{{- end }}
{{- $methods := $wu.methods }}
{{- if not (and (kindIs "slice" $methods) $methods) }}{{ fail (printf "stack.virtualization.config.workloadUpdate.methods: %v must list LiveMigrate, Evict or both; musthave never removes a live method, so pause updates by hand" $methods) }}{{ end }}
{{- range $methods }}{{ if not (has . (list "LiveMigrate" "Evict")) }}{{ fail (printf "stack.virtualization.config.workloadUpdate.methods: %v must be LiveMigrate or Evict" .) }}{{ end }}{{ end }}
{{- if ne (len $methods) (len (uniq $methods)) }}{{ fail (printf "stack.virtualization.config.workloadUpdate.methods: %v must not repeat a method" $methods) }}{{ end }}
{{- if not (and (kindIs "string" $wu.batchEvictionInterval) (regexMatch `^([0-9]+(\.[0-9]+)?(ns|us|ms|s|m|h))+$` $wu.batchEvictionInterval)) }}{{ fail (printf "stack.virtualization.config.workloadUpdate.batchEvictionInterval: %v must be a duration, such as 1m0s" $wu.batchEvictionInterval) }}{{ end }}
{{- range $k := list "infra" "workloads" }}
{{- $np := index $ $k | default dict }}
{{- if not (kindIs "map" ($np.nodeSelector | default dict)) }}{{ fail (printf "stack.virtualization.config.%s.nodeSelector: must be a map of node labels" $k) }}{{ end }}
{{- range $l, $v := $np.nodeSelector }}{{ if not (kindIs "string" $v) }}{{ fail (printf "stack.virtualization.config.%s.nodeSelector.%s: %v must be a quoted string" $k $l $v) }}{{ end }}{{ end }}
{{- if not (kindIs "slice" ($np.tolerations | default list)) }}{{ fail (printf "stack.virtualization.config.%s.tolerations: must be a list of tolerations" $k) }}{{ end }}
{{- range $np.tolerations }}{{ if not (kindIs "map" .) }}{{ fail (printf "stack.virtualization.config.%s.tolerations: %v must be a toleration map" $k .) }}{{ end }}{{ end }}
{{- end }}
{{- end }}

{{- /* virtualization.placement is the nodePlacement for config.infra or config.workloads, without empty fields; empty when both are empty */ -}}
{{- define "virtualization.placement" -}}
{{- $p := dict }}
{{- range $k, $v := . | default dict }}{{ if $v }}{{ $_ := set $p $k $v }}{{ end }}{{ end }}
{{- with $p }}{{ toJson . }}{{ end }}
{{- end }}
