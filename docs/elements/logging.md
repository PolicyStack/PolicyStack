# Logging

The [`logging`](https://github.com/PolicyStack/PolicyStack/tree/main/stack/logging) element installs the Red Hat OpenShift Logging operator into `openshift-logging`, which alone collects nothing. Its optional `forwarders` Policy sends logs to syslog, Splunk or any HTTP endpoint outside the cluster. In-cluster storage is the independent [`loki`](https://github.com/PolicyStack/PolicyStack/tree/main/stack/loki) element's job. Keys and templates are in the element [README](https://github.com/PolicyStack/PolicyStack/blob/main/stack/logging/README.md).

## Turn on forwarders

Each `config.forwarders` entry becomes one ClusterLogForwarder named after the entry, with one output and one pipeline:

```yaml
# values/environments/prod.yaml
stack:
  logging:
    enabled: true
    policies:
      forwarders:
        enabled: true
    config:
      forwarders:
        app-splunk: # (1)!
          type: splunk # (2)!
          url: https://splunk.example.com:8088 # (3)!
          logTypes: [application] # (4)!
          index: openshift # (5)!
          secret: {name: splunk-hec, token: hecToken} # (6)!
```

1.  3-54 lowercase letters, digits and hyphens. Not `logging`, which is loki's forwarder.
2.  `syslog` (also takes `rfc`), `splunk` or `http`.
3.  `tls://`, `tcp://` or `udp://` with a port for syslog; `https://` or `http://` otherwise.
4.  Any of `application`, `infrastructure`, `audit`. Each forwarder has its own ServiceAccount, bound only to the matching `collect-<type>-logs` ClusterRoles.
5.  Splunk only. A literal, or an operator template as a quoted string: `'{.log_type||"main"}'`. Unset uses the HEC token's default index.
6.  [Secrets](#secrets).

A key that doesn't fit the type, a missing required key or a bad URL scheme fails the render with the path of the entry. A later layer clears an inherited key with `null`, so it can change an entry's type or authentication.

The ClusterLogForwarder is `mustonlyhave`: a key removed from the entry is removed from the forwarder. A forwarder or log type added after the first rollout can arrive before its ServiceAccount binding; the operator reports `Authorized` `False` until its next resync, within about 3 minutes.

## Secrets

Credentials don't go in Git. Create one Secret per receiver on the hub, in the policy namespace `pstack`:

```sh
oc -n pstack create secret generic splunk-hec --from-literal=hecToken=<token>
```

The `outputs` template copies its data to `openshift-logging/<name>-output` on each cluster with `copySecretData`, and a change on the hub reaches every cluster without a commit. `secret.name` names the hub Secret; every other `secret` key names the key inside it that feeds one field:

| `secret` key | Field | Types |
|---|---|---|
| `ca` | `tls.ca`, the CA that verifies the receiver | all |
| `certificate` and `key` | `tls.certificate`, `tls.key`: a client certificate for mutual TLS. Both or neither | all |
| `token` | Splunk HEC token or HTTP bearer token | splunk (required), http |
| `username` and `password` | HTTP basic authentication. Both, and not with `token` | http |

- Syslog has no authentication; a receiver identifies the cluster by its client certificate.
- Without `ca` the collector trusts the cluster CA bundle, which includes the proxy's `trustedCA`. A receiver signed by a private CA needs `ca`.
- The copy is `musthave`: a key deleted from the hub Secret stays on the cluster until deleted there.
- A hub Secret that doesn't exist yet fails only the `outputs` template; the forwarder reading it shows in [Readiness](#readiness).

## Readiness

`forwarders-ready` reports NonCompliant until every enabled forwarder is `Ready` and its DaemonSet has at least one pod, all ready. The operator sets `Ready` before pods run and keeps it when the collector fails to connect, so both checks are needed.

??? failure "Ready doesn't prove delivery"
    - A wrong CA or unreachable receiver shows only in the collector logs: `oc logs -n openshift-logging ds/<name>`.
    - A spec the API server refuses (a syslog URL without a port) is a violation of `forwarders-clusterlogforwarders` in Governance, and no forwarder exists.
    - A spec the operator rejects shows in `oc get clusterlogforwarder <name> -n openshift-logging -o jsonpath='{.status}'`, condition `observability.openshift.io/ValidOutput-<name>`.

## Removing a forwarder

Set `enabled: false` on the entry; the other keys can stay or go:

```yaml
stack:
  logging:
    config:
      forwarders:
        app-splunk:
          enabled: false
```

Under `enforce`, `forwarders-removed` deletes the ClusterLogForwarder (stopping its DaemonSet), its ServiceAccount, `-output` Secret and ClusterRoleBindings, including `metadata-reader-openshift-logging-<name>-collector`, which the operator never deletes. Under `inform` it reports them. Once Compliant, delete the entry. On enabled entries it also deletes the binding of a type dropped from `logTypes` and the `-output` Secret when `secret` is unset.

!!! danger "Deleting the entry doesn't delete the forwarder"
    An entry removed from `config.forwarders`, or the Policy turned off, stops managing its objects and the forwarder keeps sending logs, unmanaged. Disable the entry first.

## STIG: audit logs over TLS

The [compliance](compliance.md) element's `ocp4-stig` scan checks `ocp4-stig-audit-log-forwarding-enabled` (part of CNTR-OS-000170 and -000220) and `ocp4-stig-audit-log-forwarding-uses-tls` (part of CNTR-OS-000340 and -000510). A syslog receiver over TLS with a client certificate passes both; the controls also need FIPS mode and RHCOS audit settings, which other rules check.

1.  On the hub, put the receiver's CA and the cluster's client certificate in one Secret:

    ```sh
    oc -n pstack create secret generic audit-syslog-tls \
      --from-file=ca-bundle.crt=siem-ca.pem \
      --from-file=tls.crt=client.crt \
      --from-file=tls.key=client.key
    ```

2.  Turn on the forwarder in the layer the STIG clusters share:

    ```yaml
    # values/environments/prod.yaml
    stack:
      logging:
        enabled: true
        policies:
          forwarders:
            enabled: true
        config:
          forwarders:
            audit-syslog:
              type: syslog
              url: tls://siem.example.com:6514
              logTypes: [audit]
              secret:
                name: audit-syslog-tls
                ca: ca-bundle.crt
                certificate: tls.crt
                key: tls.key
    ```

The cluster then runs ClusterLogForwarder `audit-syslog` with ServiceAccount `audit-syslog-collector` (bound to `collect-audit-logs` only), one syslog output with `rfc: RFC5424` and TLS from Secret `audit-syslog-output`, and one pipeline from input `audit`.

!!! warning "One plain-text URL fails the whole cluster"
    `ocp4-stig-audit-log-forwarding-uses-tls` fails if any ClusterLogForwarder output URL in `openshift-logging` isn't `https://` or `tls://`, so an application forwarder over `tcp://` or `http://` fails it too. Outputs without a URL, such as loki's, are ignored.

!!! warning "The audit forwarder must sort first"
    Content up to ComplianceAsCode 0.1.82 checks `ocp4-stig-audit-log-forwarding-enabled` against only the first ClusterLogForwarder by name: with `app-splunk` and `audit-syslog` it reads `app-splunk` and fails. Until your content has the fix, name the audit forwarder to sort first (loki's `logging` included), or add `audit` to each.

!!! note "Hosted control planes"
    The API server's audit log is on the management cluster, so `ocp4-stig-audit-log-forwarding-enabled` doesn't apply on the guest, and this element doesn't cover that log. `-uses-tls` still checks every forwarder on the guest.
