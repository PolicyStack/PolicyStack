# OAuth

The [`oauth`](https://github.com/PolicyStack/PolicyStack/tree/main/stack/oauth) element configures how people log in. It writes `OAuth` `cluster`, which lists the identity providers the OpenShift OAuth server offers (htpasswd, OpenID Connect, LDAP) and token lifetimes, and can make users cluster administrators. It installs no operator and follows Red Hat's [Configuring identity providers](https://docs.redhat.com/en/documentation/openshift_container_platform/4.20/html/authentication_and_authorization/configuring-identity-providers) and [Configuring the internal OAuth server](https://docs.redhat.com/en/documentation/openshift_container_platform/4.20/html/authentication_and_authorization/configuring-internal-oauth). Keys and templates are in the element [README](https://github.com/PolicyStack/PolicyStack/blob/main/stack/oauth/README.md).

## Turn it on

Create the hub Secret first, in the policy namespace `pstack` ([Secrets](#secrets)):

```sh
htpasswd -cbB users.htpasswd alice '<password>'
oc -n pstack create secret generic oauth-htpasswd --from-file=htpasswd=users.htpasswd
```

Each `config.identityProviders` entry is one provider, named after the entry. The layer that turns the element on must enable at least one, or the render fails:

```yaml
# values/environments/prod.yaml
stack:
  oauth:
    enabled: true
    config:
      identityProviders:
        local:
          type: HTPasswd
          secret: oauth-htpasswd
      clusterAdmins: [alice] # (1)!
```

1.  [Cluster admins](#cluster-admins).

On each cluster `config-oauth-<cluster>` writes the copied Secrets and CA ConfigMaps in `openshift-config`, `OAuth` `cluster` with every enabled provider in name order, and the [cluster-admin grant](#cluster-admins). `config-oauth-ready` reports NonCompliant until the `authentication` ClusterOperator is Available and not Degraded, catching what the OAuth server can't use (a Secret without the expected key, an unreadable CA, an undiscoverable issuer). A wrong password shows only as a failed login, so log in through each provider you change.

!!! danger "The element owns `OAuth` `cluster`"
    Every object uses `mustonlyhave`. At the first evaluation any provider the element doesn't declare is removed, including hand-added providers and `spec.templates` (custom login pages). Declare every provider in `oc get oauth cluster -o yaml` before turning it on. That is also why an empty provider list fails the render: it would remove every way in except `kubeadmin`.

!!! warning "Hosted control planes"
    Every object is skipped on an HCP guest (`Infrastructure` `controlPlaneTopology: External`) and shows Compliant. HyperShift writes the guest's `OAuth` from the HostedCluster's `spec.configuration.oauth`; set providers there.

## Identity providers

Each entry needs `type`. `mappingMethod` is `claim` (default), `lookup` or `add` ([Identity provider parameters](https://docs.redhat.com/en/documentation/openshift_container_platform/4.20/html/authentication_and_authorization/understanding-identity-provider#identity-provider-parameters_understanding-identity-provider)). Under `claim` a second provider returning an existing user name is refused; `add` maps it to the same `User`.

!!! warning "`add` shares cluster-admin across providers"
    Under `add`, any provider returning `alice`, or an OpenID `preferredUsername` users set themselves, logs in as `alice` with her `cluster-admin`. Keep `claim` unless the providers share one directory.

=== "HTPasswd"

    `secret` (required): hub Secret holding the htpasswd file under key `htpasswd`.

=== "OpenID"

    ```yaml
    sso:
      type: OpenID
      secret: sso-client # (1)!
      clientID: openshift
      issuer: https://sso.example.com/realms/openshift # (2)!
      claims: # (3)!
        preferredUsername: [preferred_username]
        name: [name]
        email: [email]
        groups: [groups]
      ca: | # (4)!
        -----BEGIN CERTIFICATE-----
        ...
        -----END CERTIFICATE-----
    ```

    1.  Required. Hub Secret holding the client secret under key `clientSecret`.
    2.  Required. `https://`, without query, fragment or trailing `/`.
    3.  Lists of claims, first non-empty wins. Unset, the user name is `sub`. With `groups`, the OAuth server creates a Group per claim value and syncs its members at every login.
    4.  Verifies the issuer. Unset, system roots are used. Also available: `extraScopes` and `extraAuthorizeParameters` (quote values: `max_age: "300"`).

    Register redirect URI `https://<oauth host>/oauth2callback/<provider name>`, where `<oauth host>` is `oc -n openshift-authentication get route oauth-openshift -o jsonpath='{.spec.host}'`.

=== "LDAP"

    ```yaml
    corp:
      type: LDAP
      url: ldaps://ldap.example.com/ou=users,dc=example,dc=com?uid # (1)!
      bindDN: cn=openshift,ou=services,dc=example,dc=com # (2)!
      secret: ldap-bind
      attributes: {id: [dn], preferredUsername: [uid], name: [cn], email: [mail]} # (3)!
    ```

    1.  Required. RFC 2255 search URL, `ldap://` or `ldaps://`. `insecure: true` connects to `ldap://` without TLS; the default upgrades it with StartTLS. `insecure` fails with `ldaps://` or `ca`.
    2.  `bindDN` and `secret` together or neither. The hub Secret holds the password under key `bindPassword`.
    3.  `id` required. Lists of attributes, first non-empty wins. `ca` verifies the server; unset, system roots are used.

A key that doesn't belong to the type, a missing required key or a malformed value fails the render with the entry's path. `enabled: false` removes a provider from `OAuth`; its copied Secret stays, unused.

!!! warning "Keep provider names"
    The name prefixes every identity (`local:alice`). Renaming a provider creates new identities: under `claim` existing users can't log in ("already mapped"), and OpenID needs its redirect URI registered again. Names are 1-50 lowercase letters, digits and hyphens, since they also name the copied Secret and ConfigMap.

## Secrets

Each provider's hub Secret is copied from `pstack` to `openshift-config/oauth-<provider>` with `copySecretData`, as in [Logging](logging.md#secrets). The OAuth server reads one key: `htpasswd`, `clientSecret` or `bindPassword` by type. `copySecretData` copies every key, so keep only that one.

```sh
oc -n pstack create secret generic sso-client --from-literal=clientSecret=<secret>
oc -n pstack create secret generic ldap-bind --from-literal=bindPassword=<password>
```

A hub change reaches every cluster without a commit, so adding an htpasswd user is a hub-side `oc set data`. Secrets and `OAuth` share one template on purpose: a missing hub Secret fails the whole template, so `OAuth` never names a Secret the cluster lacks and the cluster keeps what was last applied.

## Cluster admins

`clusterAdmins` lists `User` names (such as `alice` under `claim`) for Group `oauth-cluster-admins`, bound to `cluster-admin`. The element owns the Group: hand-added members are removed, and removing a name revokes that user's grant. An empty list, the default, deletes the Group and binding (template `config-oauth-admins-absent`), including same-named objects made by hand. Setting the first name or emptying the list changes two templates, so one evaluation can briefly delete the Group and binding just written (or restore ones just deleted); the next evaluation corrects it.

- Don't use `oauth-cluster-admins` in your OpenID `groups` claim or LDAP sync; the OAuth server and the element would fight over its members. Bind groups your identity provider manages yourself.
- [ACS](acs.md) maps group `cluster-admins` to Admin by default; add `oauth-cluster-admins: [Admin]` under `stack.acs.config.auth.groups` for these users.

!!! warning "Emptying the list after `kubeadmin` is gone"
    No human `cluster-admin` remains unless another binding grants it. It is recoverable: the policy controller applies Policies with its own credentials, so adding a name back in Git recreates the grant. The installer's certificate-based `kubeconfig` keeps working.

!!! note "External OIDC clusters"
    They have no OAuth server or Group kind, so the element doesn't fit them; `config-oauth-admins-absent` reports NonCompliant there.

## Token lifetimes

`accessTokenMaxAgeSeconds` (default 24 hours) and `accessTokenInactivityTimeout` (default none, at least `300s`) are written to `spec.tokenConfig` only when set, and apply to tokens issued afterwards ([Configuring token inactivity timeout](https://docs.redhat.com/en/documentation/openshift_container_platform/4.20/html/authentication_and_authorization/configuring-internal-oauth#oauth-token-inactivity-timeout_configuring-internal-oauth)).

## Removing kubeadmin

This element creates what [API Hardening's `kubeadmin` Policy](api-hardening.md#removing-kubeadmin) waits for: an identity provider and, with `clusterAdmins` set, a `cluster-admin` binding to a non-system Group. API Hardening reads cluster state and doesn't depend on this element. Its default check passes on an empty Group, so log in as one of `clusterAdmins` first, and when they are the only human cluster-admins, make removal wait for a real login:

```yaml
stack:
  apiHardening:
    enabled: true
    config:
      kubeadminRequireLogin: true
    policies:
      kubeadmin:
        enabled: true
```

That proves a login once worked under the provider name, not with today's credentials. After adopting a cluster with existing users, or changing a provider's hub Secret, log in again before turning the Policy on.

## Turning it off

The element sets no pruning ([Removal](../concepts/removal.md#what-happens-on-the-managed-cluster)): disabling it leaves `OAuth`, the copied Secrets and the `cluster-admin` grant as last written. To revoke the grant, empty `clusterAdmins` first and disable the element only once both objects are gone from every cluster. The Policy is Compliant before, during and after, so check each cluster:

```sh
oc get group oauth-cluster-admins               # Error from server (NotFound)
oc get clusterrolebinding oauth-cluster-admins  # Error from server (NotFound)
```

Removing a provider or htpasswd user stops new logins, not existing sessions. To end those: `oc delete oauthaccesstokens --field-selector userName=alice`.
