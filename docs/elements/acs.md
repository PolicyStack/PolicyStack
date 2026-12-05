# Advanced Cluster Security

The [`acs`](https://github.com/PolicyStack/PolicyStack/tree/main/stack/acs) element installs Red Hat Advanced Cluster Security (ACS) and registers clusters with it. ACS has two parts:

- **Central**: the UI, API, database and scanners. It runs once, on the ACM hub.
- **Secured cluster**: the agents on every protected cluster. Sensor watches the cluster and connects to Central; Collector and Admission Controller run alongside it.

A new secured cluster registers with Central once, using a **cluster registration secret (CRS)** you generate on the hub ([Red Hat's procedure](https://docs.redhat.com/en/documentation/red_hat_advanced_cluster_security_for_kubernetes/4.11/html/installing/installing-rhacs-on-red-hat-openshift)) and the element copies to every cluster. Sensor then gets and renews its own certificates, so an expired, replaced or revoked CRS never affects a registered cluster. Keys and templates are in the element [README](https://github.com/PolicyStack/PolicyStack/blob/main/stack/acs/README.md).

## Requirements

- ACS 4.9 or later (CRS registration is Technology Preview on 4.9, GA from 4.10).
- A default StorageClass on the hub for Central's database PVC, or Central never starts.
- The ACS `Admin` role, to generate a CRS.
- Every secured cluster reaches Central's hub Route on port 443.

## Turn it on

`enabled: true` installs the operator. Two optional Policies, both off by default, pick the role each cluster plays:

=== "Hub"

    In the hub's own layer, `values/clusters/<hubName>.yaml` ([Hub file](../reference/fleet.md#hub-file)). Central must run on the ACM hub, because the `secured` Policy reads the CRS and Central's Route from there. `central` on any other cluster starts a second Central that no cluster registers with.

    ```yaml
    stack:
      acs:
        enabled: true
        policies:
          central:
            enabled: true
          secured: # (1)!
            enabled: true
    ```

    1.  Optional. ACS then monitors the hub itself.

=== "Secured clusters"

    In any layer those clusters read, for example `values/environments/prod.yaml`.

    ```yaml
    stack:
      acs:
        enabled: true
        policies:
          secured:
            enabled: true
    ```

Defaults: OpenShift login with group `cluster-admins` as ACS `Admin` ([Access](#access)); SecurityPolicies against privilege escalation, root users and shell spawning; admission control enforcement off (the operator's default is on), because the webhook sits in every deployment's path.

## First run

1. Merge the values to the revision the hub's fleet file pins ([Promoting and rolling back](../guides/rollout.md#promoting-and-rolling-back)).
2. Wait for template `central-central-ready` of Policy `central-acs-<hubName>` to be Compliant.
3. [Generate the CRS](#generate-the-crs).
4. Each secured cluster gets the CRS copy, then its SecuredCluster, and turns Compliant.

Until step 3, `central-crs-ready` and every cluster's `secured-tls` (a `template-error`: no Secret to copy) and `secured-agents-ready` are NonCompliant, and `secured-agents` is Pending. That is expected and clears on its own once the Secret exists.

## Generate the CRS

From a shell logged in to the hub, with `roxctl` (the ACS CLI) installed:

```sh
export ROX_ENDPOINT=$(oc -n stackrox get route central -o jsonpath='{.spec.host}'):443 # (1)!
export ROX_API_TOKEN=<token with the Admin role> # (2)!
roxctl central crs generate "fleet-$(date +%Y%m%d)" --valid-for 8760h --output crs.yaml # (3)!
oc apply -n stackrox -f crs.yaml
rm crs.yaml
```

1.  Every `roxctl` command on this page reads it. On `x509: certificate signed by unknown authority`, also `export ROX_CA_CERT_FILE=<file>` holding key `ca.pem` of Secret `stackrox/central-tls`.
2.  **Platform Configuration > Integrations > API Token**. Or pass `--password` with the `admin` password from Secret `stackrox/central-htpasswd`.
3.  The CRS name in Central. Central refuses a name a non-revoked CRS already uses, so the date keeps renewals unique. 8760h is one year.

`crs.yaml` is Secret `cluster-registration-secret`, the name the operator reads, annotated with `crs.platform.stackrox.io/name`, `id` and `expires-at`. Without `--valid-for` the CRS lasts 24 hours. Any other way of writing the Secret, such as an ExternalSecret, works if it also writes the `expires-at` annotation (`spec.target.template.metadata.annotations`), or `central-crs-ready` stays NonCompliant.

### How the CRS reaches each cluster

`secured-tls` holds a Secret whose data is the hub template `{{hub copySecretData "stackrox" "cluster-registration-secret" hub}}` ([ACM policies in brief](../concepts/acm.md)), so the CRS never sits in Git. The ACM propagator reads it on the hub as ServiceAccount `acs-hub-templates` (created by `central-hub-access`, allowed to read only that Secret, the `central` Route and ManagedCluster labels) and writes it encrypted into each cluster's copy of `secured-acs-<cluster>`. The hub skips the copy; its SecuredCluster reads the original. `secured-agents` fills `centralEndpoint` from the hub Route `stackrox/central` plus `:443` and `clusterName` from the ManagedCluster name; a missing Route is an error, never an empty endpoint. The propagator watches what it read, so replacing the hub Secret re-copies it everywhere without a commit.

## Access

Users log in with their OpenShift account and get `config.auth.minimumRole` plus the roles mapped to their OpenShift groups (`oc get groups`):

```yaml
stack:
  acs:
    config:
      auth:
        groups:
          cluster-admins: [Admin] # (1)!
          sec-ops: [Analyst, Vulnerability Management Approver]
          ci-bots: [Continuous Integration]
```

1.  The default. Groups merge across layers; `null` removes one.

Roles are existing ACS role names, case-sensitive. The mapping lands in ConfigMap `stackrox/acs-declarative-configs`, which Central reloads without a restart and which makes the auth provider read-only in the ACS UI.

??? warning "Access failure cases"
    - An unknown role name doesn't fail the Policy. Central skips the rule and reports it under **Platform Configuration > System Health > Declarative configuration**.
    - A group given as a string (`sec-ops: Analyst`) fails the render with `range can't iterate over Analyst`.
    - `auth.provider: ""` drops the declarative config and every group mapping. Only the `admin` user from Secret `stackrox/central-htpasswd` can log in.

## Health

| Template | Compliant means |
|---|---|
| `central-crs-ready` | The hub's CRS has over 90 days left, so a one-year CRS turns NonCompliant after about 9 months. Checked daily, every 10 minutes while NonCompliant |
| `secured-tls` | The cluster holds the CRS copy |
| `secured-agents-ready` | Sensor is ready. A refused or expired registration shows here |

!!! warning "Not detected"
    A cluster still holding certificates from another Central (moved hub, Central reinstalled with a new CA) reports ready while disconnected. Check **Platform Configuration > Clusters** in ACS.

## Renew or rotate

When `central-crs-ready` turns NonCompliant, or right away after a leak:

1. Note the current CRS name, since applying the new one overwrites it: `oc -n stackrox get secret cluster-registration-secret -o jsonpath='{.metadata.annotations.crs\.platform\.stackrox\.io/name}'`.
2. [Generate the CRS](#generate-the-crs) again. Every cluster's copy follows.
3. Optional: `roxctl central crs revoke <name>`. `roxctl central crs list` shows every CRS with its expiry.

After a Central reinstall the CRS is invalid; generate a new one.

!!! danger "Never delete the Secret"
    Replace it with `oc apply`. The operator reads it on every reconcile, expired or not; without it (or old init bundle secrets) it fails with `InitBundleSecretsMissingError` and setting changes stop reaching the agents. A deleted copy on a cluster comes back at the next `secured-tls` evaluation. A deleted hub Secret breaks `secured-tls` everywhere and the hub's own SecuredCluster.

## Re-register a cluster

Central refuses a CRS for a cluster name (the ManagedCluster name; `local-cluster` for the hub unless ACM's `localClusterName` changed it) that has connected before. The cluster shows `secured-agents-ready` NonCompliant and a crash-looping CRS init container in Sensor (`oc -n stackrox get pods -l app=sensor`).

| Event | Steps |
|---|---|
| Rebuilt or re-created under the same name (including [lifecycle](../guides/lifecycle.md#destroy) `state: absent` then re-added); SecuredCluster or `stackrox` namespace deleted | 1 |
| Moved to another hub; Central reinstalled | 2, 3 |
| Central restored from backup | None if Sensor reconnects, else 1, 2, 3 |
| Still refused | The skipped steps, in order |

1. Hub: delete the cluster's old record, in **Platform Configuration > Clusters** or with `roxctl cluster delete --name <cluster>`.
2. Cluster, once `cluster-registration-secret` is there: delete the certificates Sensor holds, so it falls back to the CRS. `oc -n stackrox get secret -o name | grep -E '/tls-cert-|/(sensor|collector|admission-control)-tls$' | xargs oc -n stackrox delete`
3. Cluster: restart Sensor. `oc -n stackrox delete pod -l app=sensor`

## Turning it off

Turning off `secured`, `central` or the element deletes the Policies and nothing else ([Removal](../concepts/removal.md#what-happens-on-the-managed-cluster)); the cluster stays registered. Re-enabling picks up the existing SecuredCluster. If it or the namespace was deleted meanwhile, or the cluster was rebuilt, [re-register it](#re-register-a-cluster).

??? note "Clusters registered with init bundles"
    Init bundles are ACS's older registration method: TLS Secrets `sensor-tls`, `collector-tls` and `admission-control-tls` on each cluster. To adopt such clusters:

    1. `oc get central,securedcluster -A` must show Central `stackrox-central-services` and SecuredCluster `stackrox-secured-cluster-services`, both in `stackrox`. Other names get a second instance.
    2. Run ACS 4.9 or later everywhere. Lift any lower `operatorPolicies.acs.versions` pin ([Operator versions](../guides/operators.md#pinning)).
    3. [Turn the element on](#turn-it-on), previewing with a [dry run](../guides/rollout.md#dry-run), merge, then [generate the CRS](#generate-the-crs). Until then the SecuredCluster isn't touched.
    4. The element's settings merge into the existing Central and SecuredCluster. Admission control enforcement turns off unless `config.admissionControl.enabled: true`.
    5. Wait until `central-crs-ready`, `secured-tls` and `secured-agents-ready` are Compliant everywhere.

    !!! danger "Keep the old secrets"
        Leave the init bundle Secrets in place and let the bundle expire rather than revoking it: revoking cuts off every cluster still using it. Deleting them before `cluster-registration-secret` exists fails Sensor with `InitBundleSecretsMissingError`.
