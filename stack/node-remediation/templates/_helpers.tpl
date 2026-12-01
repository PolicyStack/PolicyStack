{{- /* node-remediation.seconds returns a duration such as 300s, 5m or 1h30m in whole seconds and
fails on any other form. .path names the key in the error */ -}}
{{- define "node-remediation.seconds" -}}
{{- $v := .value }}
{{- if not (and (kindIs "string" $v) (regexMatch `^([0-9]+h)?([0-9]+m)?([0-9]+s)?$` $v) (ne $v "")) }}{{ fail (printf "%s: %v must be a duration in whole seconds, such as 300s, 5m or 1h30m" .path $v) }}{{ end }}
{{- $s := 0 }}
{{- range regexFindAll `[0-9]+[hms]` $v -1 }}
{{- $unit := regexFind "[hms]$" . }}
{{- $s = add $s (mul (trimSuffix $unit . | atoi) (get (dict "h" 3600 "m" 60 "s" 1) $unit)) }}
{{- end }}
{{- $s }}
{{- end -}}

{{- /* node-remediation.duration writes a duration the way Go prints it (300s is 5m0s), the form the
operators write back, so mustonlyhave never fights a rewrite */ -}}
{{- define "node-remediation.duration" -}}
{{- $s := include "node-remediation.seconds" (dict "value" . "path" "duration") | atoi }}
{{- if ge $s 3600 }}{{ div $s 3600 }}h{{ end }}
{{- if ge $s 60 }}{{ mod (div $s 60) 60 }}m{{ end }}
{{- mod $s 60 }}s
{{- end -}}

{{- /* node-remediation.uses returns "true" when an enabled check lists remediation . */ -}}
{{- define "node-remediation.uses" -}}
{{- $r := .remediation }}
{{- range $.checks }}{{ if and (include "policy-library.enabled" . | eq "true") (has $r .remediation) }}true{{ end }}{{ end }}
{{- end -}}

{{- /* node-remediation.gate turns .entry off unless .when, keeping a layer's enabled: false */ -}}
{{- define "node-remediation.gate" -}}
{{- $_ := set .entry "enabled" (and (include "policy-library.enabled" .entry | eq "true") .when) }}
{{- end -}}

{{- /* node-remediation.validate fails the render on config the operators would reject, that leaks a
credential to Git, or that conflicts with the machine-health element. Takes the chart root */ -}}
{{- define "node-remediation.validate" -}}
{{- $p := "stack.nodeRemediation.config" }}
{{- $c := .Values.stack.nodeRemediation.config }}
{{- if dig "machineHealth" "enabled" false .Values.stack }}{{ fail "stack.nodeRemediation: turn off stack.machineHealth on this cluster. Node Health Check disables itself while a custom MachineHealthCheck exists, so the two never remediate together; pick one" }}{{ end }}
{{- range $name, $k := $c.checks }}
{{- $q := printf "%s.checks.%s" $p $name }}
{{- if not (has $name (list "workers" "controlPlane")) }}{{ fail (printf "%s: only workers and controlPlane are checks" $q) }}{{ end }}
{{- if not (kindIs "map" $k) }}{{ fail (printf "%s must be a map. To remove a check, set enabled: false" $q) }}{{ end }}
{{- range keys $k }}{{ if not (has . (list "enabled" "minHealthy" "unhealthyDuration" "remediation" "escalationTimeout")) }}{{ fail (printf "%s.%s: only enabled, minHealthy, unhealthyDuration, remediation and escalationTimeout are read" $q .) }}{{ end }}{{ end }}
{{- if include "policy-library.enabled" $k | eq "true" }}
{{- if not (regexMatch `^((100|[0-9]{1,2})%|[0-9]+)$` (toString $k.minHealthy)) }}{{ fail (printf "%s.minHealthy: %v must be a node count or a percentage from 0%% to 100%%, such as 51%%" $q $k.minHealthy) }}{{ end }}
{{- $_ := include "node-remediation.seconds" (dict "value" $k.unhealthyDuration "path" (printf "%s.unhealthyDuration" $q)) }}
{{- if not (and (kindIs "slice" $k.remediation) $k.remediation) }}{{ fail (printf "%s.remediation: list SelfNode, FenceAgents or both, in the order to try them" $q) }}{{ end }}
{{- range $k.remediation }}
{{- if not (has . (list "SelfNode" "FenceAgents")) }}{{ fail (printf "%s.remediation: %v must be SelfNode or FenceAgents" $q .) }}{{ end }}
{{- end }}
{{- if ne (len $k.remediation) (len (uniq $k.remediation)) }}{{ fail (printf "%s.remediation: list each remediation once" $q) }}{{ end }}
{{- if gt (len $k.remediation) 1 }}
{{- if lt (include "node-remediation.seconds" (dict "value" $k.escalationTimeout "path" (printf "%s.escalationTimeout" $q)) | atoi) 60 }}{{ fail (printf "%s.escalationTimeout: %v is under the 60s Node Health Check minimum" $q $k.escalationTimeout) }}{{ end }}
{{- end }}
{{- end }}
{{- end }}
{{- $f := $c.fenceAgents }}
{{- $q := printf "%s.fenceAgents" $p }}
{{- range keys $f }}{{ if not (has . (list "agent" "remediationStrategy" "parameters" "nodes" "credentials" "retryCount" "retryInterval" "timeout")) }}{{ fail (printf "%s.%s: only agent, remediationStrategy, parameters, nodes, credentials, retryCount, retryInterval and timeout are read" $q .) }}{{ end }}{{ end }}
{{- if include "node-remediation.uses" (dict "checks" $c.checks "remediation" "FenceAgents") }}
{{- if not (regexMatch `^fence_.+` (toString $f.agent)) }}{{ fail (printf "%s.agent: %v must name a fence agent, such as fence_redfish or fence_ipmilan" $q $f.agent) }}{{ end }}
{{- if not (has $f.remediationStrategy (list "OutOfServiceTaint" "ResourceDeletion")) }}{{ fail (printf "%s.remediationStrategy: %v must be OutOfServiceTaint or ResourceDeletion" $q $f.remediationStrategy) }}{{ end }}
{{- if not (and (or (kindIs "float64" $f.retryCount) (kindIs "int" $f.retryCount) (kindIs "int64" $f.retryCount)) (ge (float64 $f.retryCount) 1.0) (eq (float64 $f.retryCount) (floor $f.retryCount))) }}{{ fail (printf "%s.retryCount: %v must be a whole number of at least 1" $q $f.retryCount) }}{{ end }}
{{- $_ := include "node-remediation.seconds" (dict "value" $f.retryInterval "path" (printf "%s.retryInterval" $q)) }}
{{- $_ = include "node-remediation.seconds" (dict "value" $f.timeout "path" (printf "%s.timeout" $q)) }}
{{- if and $f.credentials (not (kindIs "string" $f.credentials)) }}{{ fail (printf "%s.credentials must be a Secret name" $q) }}{{ end }}
{{- include "node-remediation.parameters" (dict "path" (printf "%s.parameters" $q) "value" $f.parameters) }}
{{- if not (kindIs "map" ($f.nodes | default dict)) }}{{ fail (printf "%s.nodes must be a map of node name to {parameters, credentials}" $q) }}{{ end }}
{{- range $n, $v := $f.nodes }}
{{- $nq := printf "%s.nodes.%s" $q $n }}
{{- if not (regexMatch `^[a-z0-9]([-a-z0-9]*[a-z0-9])?(\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)*$` $n) }}{{ fail (printf "%s: %q must be a node name" $q $n) }}{{ end }}
{{- range keys ($v | default dict) }}{{ if not (has . (list "parameters" "credentials")) }}{{ fail (printf "%s.%s: only parameters and credentials are read" $nq .) }}{{ end }}{{ end }}
{{- include "node-remediation.parameters" (dict "path" (printf "%s.parameters" $nq) "value" ($v | default dict).parameters) }}
{{- $cred := ($v | default dict).credentials }}
{{- if and $cred (not (kindIs "string" $cred)) }}{{ fail (printf "%s.credentials must be a Secret name" $nq) }}{{ end }}
{{- if not (or $f.credentials $cred) }}{{ fail (printf "%s.credentials: set it, or %s.credentials for every node: the agent needs credentials, which never go in parameters" $nq $q) }}{{ end }}
{{- end }}
{{- if not (or $f.credentials $f.nodes) }}{{ fail (printf "%s.credentials: a check lists FenceAgents, so name a Secret in the hub's policy namespace holding --username and --password, or set credentials on every nodes entry" $q) }}{{ end }}
{{- $perNode := false }}
{{- range $f.nodes }}{{ if (. | default dict).parameters }}{{ $perNode = true }}{{ end }}{{ end }}
{{- if not $perNode }}{{ fail (printf "%s.nodes: Fence Agents Remediation requires per-node flags (nodeparameters), such as {<node>: {parameters: {--ip: 10.0.0.11}}}. Shared flags alone fence every node through the same address" $q) }}{{ end }}
{{- end }}
{{- end -}}

{{- /* node-remediation.parameters fails unless .value is a map of agent flags to scalar values, with no
password flag and a valid --action */ -}}
{{- define "node-remediation.parameters" -}}
{{- if not (kindIs "map" (.value | default dict)) }}{{ fail (printf "%s must be a map of agent flag to value, such as {--ip: 10.0.0.1}" .path) }}{{ end }}
{{- range $k, $v := .value }}
{{- if not (regexMatch `^--[a-zA-Z0-9][-a-zA-Z0-9_]*$` $k) }}{{ fail (printf "%s: %q must be an agent flag such as --ip" $.path $k) }}{{ end }}
{{- if contains "passw" (lower $k) }}{{ fail (printf "%s.%s: credentials never go in Git; put the flag in the hub Secret named by credentials" $.path $k) }}{{ end }}
{{- if or (kindIs "map" $v) (kindIs "slice" $v) }}{{ fail (printf "%s.%s must be a single value; use '' for a flag without one" $.path $k) }}{{ end }}
{{- if and (eq $k "--action") (not (has (toString $v) (list "reboot" "off"))) }}{{ fail (printf "%s.--action: %v must be reboot or 'off', quoted: YAML reads a bare off as false" $.path $v) }}{{ end }}
{{- end }}
{{- end -}}

{{- /* node-remediation.name returns the NodeHealthCheck name of check . */ -}}
{{- define "node-remediation.name" -}}
{{- get (dict "workers" "nhc-workers" "controlPlane" "nhc-control-plane") . }}
{{- end -}}
