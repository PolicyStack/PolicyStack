# External Secrets

The [`eso`](https://github.com/PolicyStack/PolicyStack/tree/main/stack/eso) element installs the External Secrets Operator for Red Hat OpenShift and starts its controllers. The controllers read secrets from an external provider, such as Vault or a cloud secret manager, and write them into Kubernetes Secrets. What to read, and from where, comes from `SecretStore`, `ClusterSecretStore` and `ExternalSecret` objects. The element writes none of them: add them yourself, or in an element of your own, once the controllers run.

It follows Red Hat's [External Secrets Operator for Red Hat OpenShift](https://docs.redhat.com/en/documentation/openshift_container_platform/4.20/html/security_and_compliance/external-secrets-operator-for-red-hat-openshift).

!!! warning "One External Secrets Operator per cluster"
    Red Hat does not support running this operator next to the community External Secrets Operator. Uninstall the community one, and delete its `OperatorConfig`, before turning the element on.

## Turn it on

```yaml
# values/environments/prod.yaml
stack:
  eso:
    enabled: true
```

The element has no settings. On each cluster it renders three Policies, each waiting for the one before it to be Compliant:

| Policy | What it does |
|---|---|
| `install-eso-<cluster>` | Subscribes to `openshift-external-secrets-operator`, channel `stable-v1`, in namespace `external-secrets-operator` |
| `config-eso-<cluster>` | Writes `ExternalSecretsConfig` `cluster`, once the operator's CSV has succeeded. Installing the operator starts no controller; this object makes the operator deploy `external-secrets`, `external-secrets-webhook` and `external-secrets-cert-controller` into namespace `external-secrets` |
| `ready-eso-<cluster>` | Inform-only. NonCompliant until `ExternalSecretsConfig` `cluster` reports `Ready` and the three Deployments are `Available` |

`ready-eso` checks the Deployments as well because the operator sets `Ready` as soon as it has applied its objects, before any pod runs.

The object `config-eso` writes is Red Hat's example, without its optional labels:

```yaml
apiVersion: operator.openshift.io/v1alpha1
kind: ExternalSecretsConfig
metadata:
  name: cluster
spec:
  controllerConfig:
    networkPolicies:
      - name: allow-external-secrets-egress
        componentName: ExternalSecretsCoreController
        egress:
          - {}
```

## Egress

The operator puts a deny-all NetworkPolicy on namespace `external-secrets` and allows only DNS, the API server and webhook calls. Without another rule, the controller runs but can't reach any provider outside the cluster. `allow-external-secrets-egress` is that rule: `egress: [{}]` lets the core controller pods connect to any address. The webhook and cert controller keep the operator's restrictions.

!!! note "Security review"
    The controller can open connections to any destination. That is Red Hat's documented default. Narrowing it to your providers' addresses isn't offered.

Behind a cluster-wide proxy there is nothing to set. OLM gives the operator the cluster's proxy settings, the operator passes them to the controllers as `HTTP_PROXY`, `HTTPS_PROXY` and `NO_PROXY`, and the allow-all rule includes the proxy.

## The element owns `ExternalSecretsConfig` `cluster`

`config-eso` uses `mustonlyhave`. Anything else in the object's `spec` is removed on the next evaluation: a log level, a proxy override, a second network policy. Labels, annotations and the operator's finalizer are left alone.

!!! danger "Network policy entries can't be removed"
    The API server refuses any update that removes an entry from `networkPolicies` or changes its `name` or `componentName`. If someone adds an entry by hand, `config-eso` can't remove it and stays NonCompliant with that error. Either add the entry to `stack/eso/converters/config/external-secrets.yaml` in your repository, or delete the object: the operator removes only its finalizer and leaves the controllers running, and the next evaluation writes the object again.

## Not configured

| Feature | State |
|---|---|
| cert-manager as the webhook certificate provider | Off. The operator's cert controller issues the webhook certificate, so the cert-manager Operator isn't needed. It can be turned on later by adding `controllerConfig.certProvider.certManager` to the object. After that `mode` can't be changed, Red Hat's procedure has you delete the `external-secrets-cert-controller` Deployment by hand, and `ready-eso`'s check on that Deployment has to go |
| Bitwarden Secrets Manager provider | Off |
| Log level, replicas, resources, scheduling | Operator defaults |
