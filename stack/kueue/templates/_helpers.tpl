{{- /* kueue.validate fails the render on config the Kueue API would reject or that names a missing object */ -}}
{{- define "kueue.validate" -}}
{{- $frameworks := list "BatchJob" "RayJob" "RayCluster" "RayService" "JobSet" "MPIJob" "PaddleJob" "PyTorchJob" "TFJob" "TrainJob" "XGBoostJob" "JaxJob" "AppWrapper" "Pod" "Deployment" "StatefulSet" "LeaderWorkerSet" "SparkApplication" }}
{{- if not .frameworks }}{{ fail "stack.kueue.config.frameworks: list at least one workload kind" }}{{ end }}
{{- range .frameworks }}
{{- if not (has . $frameworks) }}{{ fail (printf "stack.kueue.config.frameworks: %v is not one of %s" . (join ", " $frameworks)) }}{{ end }}
{{- end }}
{{- if ne (len .frameworks) (len (uniq .frameworks)) }}{{ fail "stack.kueue.config.frameworks: list each kind once" }}{{ end }}
{{- $name := `^[a-z0-9]([-a-z0-9]*[a-z0-9])?(\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)*$` }}
{{- $label := `^[a-z0-9]([-a-z0-9]*[a-z0-9])?$` }}
{{- $flavors := dict }}
{{- range $f, $v := .resourceFlavors }}
{{- if not (regexMatch $name $f) }}{{ fail (printf "stack.kueue.config.resourceFlavors: %q must be a lowercase Kubernetes object name" $f) }}{{ end }}
{{- range keys ($v | default dict) }}{{ if not (has . (list "nodeLabels" "tolerations" "enabled")) }}{{ fail (printf "stack.kueue.config.resourceFlavors.%s.%s: only nodeLabels, tolerations and enabled are read" $f .) }}{{ end }}{{ end }}
{{- if include "policy-library.enabled" $v | eq "true" }}{{ $_ := set $flavors $f true }}{{ end }}
{{- end }}
{{- $queues := dict }}
{{- range $q, $v := .clusterQueues }}
{{- if not (regexMatch $name $q) }}{{ fail (printf "stack.kueue.config.clusterQueues: %q must be a lowercase Kubernetes object name" $q) }}{{ end }}
{{- range keys ($v | default dict) }}{{ if not (has . (list "flavors" "enabled")) }}{{ fail (printf "stack.kueue.config.clusterQueues.%s.%s: only flavors and enabled are read" $q .) }}{{ end }}{{ end }}
{{- if include "policy-library.enabled" $v | eq "true" }}
{{- $_ := set $queues $q true }}
{{- if not $v.flavors }}{{ fail (printf "stack.kueue.config.clusterQueues.%s.flavors: list at least one {name, quota}" $q) }}{{ end }}
{{- $group := dict }}
{{- $seen := dict }}
{{- range $v.flavors }}
{{- if not (hasKey $flavors (toString .name)) }}{{ fail (printf "stack.kueue.config.clusterQueues.%s.flavors: %v is not an enabled resourceFlavors key" $q .name) }}{{ end }}
{{- if hasKey $seen .name }}{{ fail (printf "stack.kueue.config.clusterQueues.%s.flavors: %s is listed twice" $q .name) }}{{ end }}
{{- $_ := set $seen .name true }}
{{- if not .quota }}{{ fail (printf "stack.kueue.config.clusterQueues.%s.flavors: %s needs a quota, such as {cpu: 8, memory: 32Gi}" $q .name) }}{{ end }}
{{- $flavor := .name }}
{{- $set := keys .quota | sortAlpha | join "," }}
{{- range keys .quota }}
{{- $other := index $group . | default $set }}
{{- if ne $other $set }}{{ fail (printf "stack.kueue.config.clusterQueues.%s: flavor %s quotas [%s], but an earlier flavor quotas %s with [%s]. Kueue needs flavors that share a resource to quota the same resources; put the others in their own flavor entry" $q $flavor $set . $other) }}{{ end }}
{{- $_ := set $group . $set }}
{{- end }}
{{- end }}
{{- end }}
{{- end }}
{{- range $n, $v := .namespaces }}
{{- if not (regexMatch $label $n) }}{{ fail (printf "stack.kueue.config.namespaces: %q must be a namespace name" $n) }}{{ end }}
{{- range keys ($v | default dict) }}{{ if not (has . (list "clusterQueue" "enabled")) }}{{ fail (printf "stack.kueue.config.namespaces.%s.%s: only clusterQueue and enabled are read" $n .) }}{{ end }}{{ end }}
{{- with ($v | default dict).clusterQueue }}
{{- if not (hasKey $queues .) }}{{ fail (printf "stack.kueue.config.namespaces.%s.clusterQueue: %v is not an enabled clusterQueues key" $n .) }}{{ end }}
{{- end }}
{{- end }}
{{- end }}

{{- /* kueue.resourceGroups turns an ordered flavors list into ClusterQueue resourceGroups: flavors that quota
the same resources share a group, groups and flavors keep list order, resources are sorted */ -}}
{{- define "kueue.resourceGroups" -}}
{{- $order := list }}
{{- $groups := dict }}
{{- range . }}
{{- $quota := .quota }}
{{- $names := keys $quota | sortAlpha }}
{{- $set := join "," $names }}
{{- if not (hasKey $groups $set) }}{{ $order = append $order $set }}{{ $_ := set $groups $set list }}{{ end }}
{{- $resources := list }}
{{- range $names }}{{ $resources = append $resources (dict "name" . "nominalQuota" (index $quota .)) }}{{ end }}
{{- $_ := set $groups $set (append (index $groups $set) (dict "name" .name "resources" $resources)) }}
{{- end }}
{{- $out := list }}
{{- range $order }}{{ $out = append $out (dict "coveredResources" (splitList "," .) "flavors" (index $groups .)) }}{{ end }}
{{- toYaml $out }}
{{- end }}
