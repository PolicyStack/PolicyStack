# External Secrets

The [`eso`](https://github.com/PolicyStack/PolicyStack/tree/main/stack/eso) element installs the External Secrets Operator for Red Hat OpenShift and starts its controllers, following Red Hat's [External Secrets Operator for Red Hat OpenShift](https://docs.redhat.com/en/documentation/openshift_container_platform/4.20/html/security_and_compliance/external-secrets-operator-for-red-hat-openshift). The controllers copy secrets from a provider such as Vault or a cloud secret manager into Kubernetes Secrets, as `SecretStore`, `ClusterSecretStore` and `ExternalSecret` objects say. The element writes none of those: add them yourself, or in your own element.

!!! warning "One External Secrets Operator per cluster"
    Red Hat doesn't support this operator next to the community one. Uninstall the community operator and delete its `OperatorConfig` first.

## Turn it on

```yaml
# values/environments/prod.yaml
stack:
  eso:
    enabled: true
```

The element has no settings. Its three Policies each wait for the one before ([README](https://github.com/PolicyStack/PolicyStack/blob/main/stack/eso/README.md)):

1. `install-eso-<cluster>` installs the operator.
2. `config-eso-<cluster>` writes `ExternalSecretsConfig` `cluster` once the CSV has succeeded. Installing the operator starts no controller; this object makes it deploy `external-secrets`, `external-secrets-webhook` and `external-secrets-cert-controller` into namespace `external-secrets`.
3. `ready-eso-<cluster>` only reports. It is NonCompliant until the config reports `Ready` and the three Deployments are `Available`, because the operator sets `Ready` before any pod runs.

The object is Red Hat's example without its optional labels:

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
          - {} # (1)!
```

1.  The operator's deny-all NetworkPolicy allows only DNS, the API server and webhooks. This rule lets the core controller reach any address, so it can reach providers; narrowing it isn't offered. A cluster-wide proxy needs nothing: OLM passes its settings through to the controllers.

## The element owns `ExternalSecretsConfig` `cluster`

`config-eso` uses `mustonlyhave`: anything else in `spec` (a log level, a proxy override, another network policy) is removed. Labels, annotations and finalizers are left alone.

!!! danger "Network policy entries can't be removed"
    The API server refuses an update that removes a `networkPolicies` entry or changes its `name` or `componentName`. A hand-added entry leaves `config-eso` NonCompliant with that error. Add the entry to `stack/eso/converters/config/external-secrets.yaml` in your repository, or delete the object: the operator removes only its finalizer, the controllers keep running, and the next evaluation writes it again.

## Not configured

- **cert-manager as webhook certificate provider**: off; the operator's cert controller issues it. Adding `controllerConfig.certProvider.certManager` later is one-way, Red Hat's procedure deletes the `external-secrets-cert-controller` Deployment by hand, and `ready-eso`'s check on it must go.
- **Bitwarden Secrets Manager provider**: off.
- **Log level, replicas, resources, scheduling**: operator defaults.
