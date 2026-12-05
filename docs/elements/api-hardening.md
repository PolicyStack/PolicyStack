# API Hardening

The [`api-hardening`](https://github.com/PolicyStack/PolicyStack/tree/main/stack/api-hardening) element applies Red Hat's day-2 security procedures: etcd encryption, the API server audit profile, TLS security profiles, console banners and removing `kubeadmin`. It installs no operator. Each setting ships off and is turned on by itself; the element alone renders no Policy. Keys, allowed values and templates are in the element [README](https://github.com/PolicyStack/PolicyStack/blob/main/stack/api-hardening/README.md).

## Turn it on

Turn on the templates you want and change a value only where the default doesn't suit you:

```yaml
# values/environments/prod.yaml
stack:
  apiHardening:
    enabled: true
    config:
      apiServerTLSProfile: Modern # (1)!
    policies:
      config:
        templates:
          etcd-encryption: {enabled: true}
          audit-profile: {enabled: true}
          apiserver-tls: {enabled: true}
      kubeadmin:
        enabled: true
```

1.  A value outside the allowed list fails the render once its template is on. Each section below says why a value Red Hat allows is left out.

`APIServer` `cluster` and the default `IngressController` are shared with other elements and operators, so their templates use `musthave` and set only their own field. Each change means several minutes of rolling API server or router restarts.

!!! note "Turning a template off doesn't revert"
    `musthave` never removes a field, so the cluster keeps the last value applied. To go back, keep the template on with the Red Hat default (`Default` audit, `Intermediate` TLS, `identity` to decrypt etcd) and turn it off once the cluster reports it. For ingress see [TLS security profiles](#tls-security-profiles).

!!! warning "Hosted control planes"
    Every template skips its objects on a hosted control plane (HCP) guest (`Infrastructure` `controlPlaneTopology: External`) and shows Compliant. HyperShift overwrites the guest's `APIServer` and `kubeadmin` Secret from the HostedCluster: set `spec.secretEncryption`, `spec.configuration.apiServer` and `spec.configuration.oauth` (which also removes `kubeadmin`) there. The guest router follows the APIServer profile. The HostedCluster has no console banner or router profile setting.

## etcd encryption

Follows [Enabling etcd encryption](https://docs.redhat.com/en/documentation/openshift_container_platform/4.20/html/etcd/etcd-encrypt). Encrypts the values of Secrets, ConfigMaps, Routes and OAuth tokens; names, namespaces and resource types stay plain.

- `aesgcm` and `aescbc` use 32-byte keys the cluster rotates every 7 days. Red Hat prefers neither, and switching between them re-encrypts everything.
- `identity` decrypts.
- KMS is left out: Technology Preview in 4.20, needs `TechPreviewNoUpgrade`, API still changing.

Encryption takes 20 minutes or more. The policy goes Compliant when the field is set, not when encryption finishes. Check progress:

```sh
for r in openshiftapiserver kubeapiserver authentication.operator.openshift.io; do
  oc get $r -o=jsonpath='{range .items[0].status.conditions[?(@.type=="Encrypted")]}{.reason}{": "}{.message}{"\n"}{end}'
done
```

All three report `EncryptionCompleted` (`DecryptionCompleted` after `identity`) when done, `EncryptionInProgress`/`DecryptionInProgress` while running. A switch between `aesgcm` and `aescbc` reads `EncryptionCompleted` throughout, so it can't show when re-encryption finishes.

!!! warning "Backups"
    Don't back up etcd until encryption completes. Restoring an encrypted backup needs the keys in `static_kuberesources_<datetimestamp>.tar.gz`; store that file apart from the snapshot.

## Audit profile

Follows [Configuring the audit log policy](https://docs.redhat.com/en/documentation/openshift_container_platform/4.20/html/security_and_compliance/audit-log-policy-config). Sets `spec.audit.profile` for the Kubernetes, OpenShift and OAuth API servers and the OAuth server.

| Profile | Logs |
|---|---|
| `Default` | Metadata of every request, plus OAuth token request bodies. Every cluster starts here |
| `WriteRequestBodies` | Plus the body of every create, update, patch and delete |
| `AllRequestBodies` | Plus the body of every read. Most CPU, memory and disk I/O |

Secrets, Routes and OAuthClients are always logged at metadata level. `None` (no audit log) is left out, and so are per-group `customRules`, since `musthave` could never change or reorder one. The rollout is done when this prints `AllNodesAtLatestRevision`:

```sh
oc get kubeapiserver -o=jsonpath='{range .items[0].status.conditions[?(@.type=="NodeInstallerProgressing")]}{.reason}{"\n"}{.message}{"\n"}{end}'
```

## TLS security profiles

Follows [Configuring TLS security profiles](https://docs.redhat.com/en/documentation/openshift_container_platform/4.20/html/security_and_compliance/tls-security-profiles).

| Template | Sets | Used by |
|---|---|---|
| `apiserver-tls` | `APIServer` `spec.tlsSecurityProfile` | Kubernetes API server, controller manager, scheduler, OpenShift and OAuth API servers, OAuth server, etcd, Machine Config Server. Not the kubelet (`KubeletConfig` has its own) |
| `ingress-tls` | Default `IngressController` `spec.tlsSecurityProfile` | The router, for `*.apps` |

`Intermediate` (TLS 1.2, the default) suits most clients; `Modern` (TLS 1.3) locks out anything older. `Old` is left out because it allows TLS 1.0, `Custom` because `musthave` merges cipher lists so a cipher could never be removed.

A router without its own profile follows the API server's, so `ingress-tls` is only needed for a different router profile. Once `ingress-tls` has applied one, the router stops following the API server even after the template is off. To make it follow again, turn the template off and remove the field:

```sh
oc patch ingresscontroller default -n openshift-ingress-operator --type=json \
  -p '[{"op":"remove","path":"/spec/tlsSecurityProfile"}]'
```

A profile change leaves the old profile's empty key (`modern: {}`), which the operators ignore. Ciphers can change between OpenShift releases, so an upgrade may roll the API servers or routers again. `oc get ingresscontroller default -n openshift-ingress-operator -o jsonpath='{.status.tlsProfile}'` shows what is in effect.

## Console banners

Follows [Creating custom notification banners](https://docs.redhat.com/en/documentation/openshift_container_platform/4.20/html/web_console/customizing-web-console#creating-custom-notification-banners_customizing-web-console). Each `consoleBanners` entry becomes a cluster-scoped `ConsoleNotification` named by its key:

```yaml
stack:
  apiHardening:
    config:
      consoleBanners:
        authorized-use:
          text: "Authorized use only. Activity is monitored." # (1)!
          location: BannerTopBottom # (2)!
          color: "#fff"
          backgroundColor: "#c9190b"
        maintenance:
          text: "Maintenance Saturday 02:00 UTC"
          link: {href: "https://status.example.com", text: "Status page"} # (3)!
    policies:
      config:
        templates:
          console-banners: {enabled: true}
```

1.  Required.
2.  `BannerTop` (default), `BannerBottom` or `BannerTopBottom`.
3.  Both fields required; `href` must start with `https://`.

The element owns each banner (`mustonlyhave`): a field removed from an entry is removed from the banner. Layers merge entries by key. Without the Console capability the `ConsoleNotification` kind doesn't exist and the template reports NonCompliant.

To delete a banner, set `enabled: false` on its entry (`text` is then optional). `config-console-banners-removed`, which renders only while an entry is disabled, deletes the `ConsoleNotification` under `enforce`, or reports it under `inform`. Once `config-api-hardening-<cluster>` is Compliant, delete the entry.

!!! warning "Deletion matches by name"
    Any `ConsoleNotification` named after a disabled entry is deleted, including one created by hand. An entry removed from `consoleBanners`, or set to `null`, stays on the cluster unmanaged; delete it with `oc delete consolenotification <name>`.

## Removing kubeadmin

Follows [Removing the kubeadmin user](https://docs.redhat.com/en/documentation/openshift_container_platform/4.20/html/authentication_and_authorization/removing-kubeadmin). Deleting Secret `kube-system/kubeadmin` can't be undone, and deleting it before another user is cluster-admin means reinstalling the cluster. `kubeadmin-removal` deletes it only when both hold:

1.  `OAuth` `cluster` lists at least one identity provider.
2.  A ClusterRoleBinding to `cluster-admin` names a User or Group outside `system:` and other than `kube:admin`.

Until then `kubeadmin-absent` reports NonCompliant while the Secret exists. The [OAuth](oauth.md) element writes a provider and Group that meet both.

!!! danger "Check that someone can log in first"
    The default check proves the binding exists, not that it works: a Group nobody belongs to, or a misconfigured provider, passes. Log in as that cluster-admin before turning the Policy on, or set `kubeadminRequireLogin`.

`config.kubeadminRequireLogin: true` (default `false`; any other value fails the render) adds two conditions:

- **Login:** a User bound to `cluster-admin`, directly or through a Group, has an identity from a provider `OAuth` lists now. The OAuth server records the identity (`local:alice`) at first login and never removes it, so this proves a login once worked under that provider name, not with today's credentials. Log in again after changing a provider's credentials. With `mappingMethod: lookup`, identities are created by hand, so it proves only that someone created one.
- **Settled:** the `authentication` ClusterOperator is Available, not Progressing and not Degraded.

??? note "Edge cases"
    - Clusters with external OIDC authentication have no OAuth identity providers, so the Secret is never deleted and the Policy stays NonCompliant. Leave `kubeadmin` off there.
    - The installer's certificate-based `kubeconfig` still works after `kubeadmin` is gone. Keep it as the break-glass credential.
    - Clusters built by Hive or the assisted installer keep a copy of the `kubeadmin` password on the hub (`spec.clusterMetadata.adminPasswordSecretRef`). It stops working once the Secret is deleted.
