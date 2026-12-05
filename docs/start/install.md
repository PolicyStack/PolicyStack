# Installation

This page takes you from an empty Git repository to a hub that runs PolicyStack. You apply one ApplicationSet by hand; from then on the hub's Argo CD installs the rest of PolicyStack from your repository, and ACM delivers the Policies it renders ([ACM policies in brief](../concepts/acm.md)). Three terms come up on every step:

- An **element** is a Helm chart under `stack/` that turns settings for one product into Policies. Every element ships off, except `upgrade`, which acts only when a fleet file sets `version` or `channel`.
- A **layer** is a values file under `values/` that turns elements on and configures them.
- A **fleet file** enrolls one cluster and lists the layers it reads: `fleet/<cluster>.yaml` for a managed cluster, `fleet/hubs/<hub>.yaml` for the hub, which manages itself.

1. [Check the prerequisites](#prerequisites)
2. [Create your repository](#create-your-repository), with the hub's fleet file
3. [Install the operators](#install-the-operators) (skip on a hub that already runs ACM)
4. [Install PolicyStack](#install-policystack)

Then onboard a cluster in [First cluster](first-cluster.md), and read [How PolicyStack works](../concepts/overview.md) for the full model. Run every command from the root of your repository's clone, logged in to the hub as a cluster administrator.

| Placeholder | Meaning | Example |
|---|---|---|
| `<hub>` | The hub's name in PolicyStack (`hubName`). Every hub's own ManagedCluster is `local-cluster` by default, so PolicyStack needs a unique name to pick the hub's files ([The hub](../concepts/architecture.md#the-hub)). Lowercase DNS label, at most 30 characters ([Naming limits](../concepts/policies.md#naming-limits)). | `hub-east` |
| `<org>/<repo>` | Your GitHub org and repository | `acme/fleet` |

!!! warning "Choose `hubName` once"
    Changing it deletes and recreates the hub's own Applications and Policies, and abandons the clusters this hub built until their fleet files name the new hub. Two active hubs with one `hubName` apply the same hub file and build the same clusters.

## Prerequisites

The hub and your Git server:

- An empty Git repository, private or public. Argo CD reads any Git server; the shipped CI runs on GitHub and GitLab ([CI workflows](../reference/ci.md)).
- ACM 2.16, OpenShift 4.20 and OpenShift GitOps 1.18 or later ([Support](../reference/compatibility.md#support)). Building clusters needs more ([Cluster lifecycle prerequisites](../guides/lifecycle.md#prerequisites)).
- MultiClusterHub self-management on, the ACM default. It creates the hub's ManagedCluster (`local-cluster` unless the MultiClusterHub sets `localClusterName`), labelled `local-cluster`. Without it the hub never reads `fleet/hubs/<hub>.yaml` and gets nothing. On a hub that already runs ACM, check it: `oc get managedclusters -l local-cluster=true` shows AVAILABLE `True`.
- On a hub that already runs OpenShift GitOps, its default Argo CD instance `openshift-gitops`. PolicyStack's objects and RBAC target that instance only.
- Not a passive DR hub. There, install PolicyStack only at takeover ([Hub disaster recovery](../guides/lifecycle.md#hub-disaster-recovery)).

### Your workstation

Install these once on the Linux or macOS machine you run every command from. A disconnected workstation: [Workstation](../guides/disconnected.md#workstation).

1.  git 2.43 or later, make, and a git identity. make runs `mise run validate`; the launcher commits under your identity.

    ```sh
    sudo dnf install -y git make       # RHEL, Fedora
    sudo apt-get install -y git make   # Ubuntu, Debian (22.04 and 12: newer git from backports)
    xcode-select --install             # macOS
    git config --global user.name "Your Name"   # skip both if git already knows you
    git config --global user.email you@example.com
    ```

2.  [mise](https://mise.jdx.dev). It installs every other tool (uv, Python, Helm, the validator) at the versions your repository's `mise.toml` pins, and puts them on your `PATH` inside the repository. Other shells: [Getting started with mise](https://mise.jdx.dev/getting-started.html).

    ```sh
    curl https://mise.run | sh
    echo 'export PATH="$HOME/.local/bin:$PATH"' >> ~/.bashrc
    echo 'eval "$(mise activate bash)"' >> ~/.bashrc
    exec bash
    ```

3.  `oc`, logged in to the hub. Use your hub's OpenShift minor in place of `4.20`; on arm64 or macOS take the matching archive from the [OpenShift mirror](https://mirror.openshift.com/pub/openshift-v4/), or download it from the hub console (**?** > **Command line tools**).

    ```sh
    curl -fsSL https://mirror.openshift.com/pub/openshift-v4/x86_64/clients/ocp/stable-4.20/openshift-client-linux.tar.gz \
      | tar -xz -C ~/.local/bin oc
    oc login https://api.<hub-domain>:6443
    oc auth can-i '*' '*' --all-namespaces   # yes
    ```

## Create your repository

Argo CD reads only your repository; upstream ships no fleet files and no live configuration. The launcher copies the framework and the elements you pick from an upstream release with [copier](https://copier.readthedocs.io) and records what it copied, so `mise run update` can later merge a newer release ([Upgrading PolicyStack](../guides/upgrading.md)). Your repository doesn't exist yet, so run the launcher straight from a release tag:

<!-- x-release-please-start-version -->

```sh
mise x uv@0.13 -- uvx --python 3.14 \
  --from 'git+https://github.com/PolicyStack/PolicyStack.git@v2.0.1#subdirectory=tools/policystack' \
  policystack install ~/<repo> # (1)!
```

1.  uvx fetches the launcher from the tag in `--from` and runs it; nothing is cloned or installed for good. Any tag from the [releases page](https://github.com/PolicyStack/PolicyStack/releases) works: the launcher then offers every release, newest first. The first run downloads Python packages from PyPI, and Python 3.14 if uv finds none ([Launcher requirements](../reference/launcher.md#requirements)). `~/<repo>` must not be inside a Git work tree.

<!-- x-release-please-end -->

It asks four things (arrow keys move, space ticks, Enter confirms, typing filters):

| Prompt | Pick |
|---|---|
| `Release` | The newest. A release upstream found broken is shown with its reason and can't be picked. |
| `Elements` | What you want now; `mise run ps -- add <element>` adds more later ([add](../reference/launcher.md#add)). `acm`, `gitops` and `upgrade` are always installed. |
| `Example values files` | None, or the shared layers that fit your clusters. Each is yours once copied and turns its elements on as soon as a fleet file lists it, so read it first ([Example files](../concepts/values.md#example-files)). |
| `Hub name` | Your `<hub>`. The launcher writes the hub's two files, `fleet/hubs/<hub>.yaml` and `values/clusters/<hub>.yaml`, into the first commit ([The hub's files](#add-the-hubs-fleet-file)). Leave it empty to write them yourself. |

It prints what it will create, asks `Proceed?`, and makes one commit:

<!-- x-release-please-start-version -->

```text
PolicyStack v2.0.1 into /home/me/fleet
  framework: install/, lifecycle/, lib/, tools/, CI, mise.toml
  elements: acm, gitops, odf, storage-nodes, upgrade
    + storage-nodes needed by odf
  hub fleet file: fleet/hubs/hub-east.yaml (revision: main)
  hub values file: values/clusters/hub-east.yaml (gitops instance and link off)
...
created /home/me/fleet: one commit on main, nothing pushed.
Next:
  1. cd /home/me/fleet && mise trust && mise install
  2. git remote add origin <your repository URL> && git push -u origin main
  ...
```

<!-- x-release-please-end -->

A `+` line is an element you didn't pick that the install adds, and why. `Next` is the rest of this page and [First cluster](first-cluster.md), in order, with links to the docs of the release you installed. If anything fails, or you press Ctrl-C, the directory is removed. Every summary line, flag and the no-hub-name variant of `Next`: [install](../reference/launcher.md#install).

The hub reads `fleet/hubs/<hub>.yaml` from the default branch and gets nothing until it is there. The launcher writes it with only `revision: main`, next to `values/clusters/<hub>.yaml`, the hub's own layer, which keeps PolicyStack off the Argo CD instance that delivers it ([Hub file](../reference/fleet.md#hub-file)). Both names must match the `hubName` you bootstrap with, or the hub reads nothing. Without a hub name, write and commit both files as [install](../reference/launcher.md#install) shows before you push.
{: #add-the-hubs-fleet-file }

Trust the repository's `mise.toml`, install the tools it pins, and push:

```sh
cd ~/<repo> && mise trust && mise install
git remote add origin https://github.com/<org>/<repo>.git
git push -u origin main
```

??? failure "`mise install` fails with a 404 for `policystack-validator`"
    A release attaches its validator binaries a few minutes after its tag appears. Wait and rerun
    `mise install`. A 404 that lasts more than an hour means the upload failed: report it upstream.

You now have the framework (`install/`, `lifecycle/`, `lib/`, `tools/`, CI workflows, hooks, `mise.toml`, the root `values.yaml`) and one directory per element under `stack/`. Each records the release it came from in `.copier-answers.yml`, which updates and the validator read: never edit it ([Answers files](../guides/upgrading.md#answers-files)). Who owns which path: [The repository](../concepts/overview.md#the-repository). From here on, run the launcher as `mise run ps`. Other ways in: [Release candidates](../reference/launcher.md#release-candidates), [Without the launcher](../reference/launcher.md#without-the-launcher).

## Install the operators

On a new hub, this installs ACM and OpenShift GitOps and creates the MultiClusterHub, with the same names and specs the `acm` and `gitops` elements enforce. The operators stay as installed here until you [hand them to PolicyStack](#hand-the-operators-to-policystack). The last `-f` is the hub's own layer; settings you put there now are the ones handover enforces later.

!!! danger "Hub that already runs ACM or GitOps: don't run this command as is"
    The chart always renders both operators. Next to an existing GitOps it adds a second OperatorGroup, and OLM marks the running operator `Failed` and stops upgrading it. Follow [Existing hub](../reference/install.md#existing-hub) instead.

```sh
until helm template install/operators -f stack/acm/values.yaml -f stack/gitops/values.yaml \
      -f values/clusters/<hub>.yaml | oc apply -f - && oc get argocd/openshift-gitops -n openshift-gitops; do sleep 30; done # (1)!
```

1.  The first passes fail with `no matches for kind "MultiClusterHub"` until ACM registers its CRD. The loop ends once GitOps has created its default Argo CD instance, `openshift-gitops`. `helm` only renders here: no Helm release is left behind.

The MultiClusterHub takes about 10 minutes:

```sh
oc wait mch/multiclusterhub -n open-cluster-management --for=jsonpath='{.status.phase}'=Running --timeout=20m
oc wait argocd/openshift-gitops -n openshift-gitops --for=jsonpath='{.status.phase}'=Available --timeout=10m
oc get managedclusters -l local-cluster=true   # local-cluster, AVAILABLE True
```

??? failure "The loop never ends"
    Stop it and read the `oc` error. The usual cause is an unreachable catalog: `NotFound` from the command below means `redhat-operators` isn't reachable. On a disconnected hub, pass your mirror layer (next box).

    ```sh
    oc get packagemanifest advanced-cluster-management openshift-gitops-operator -n openshift-marketplace
    ```

    The chart also fails with `versions and upgradeApproval pins apply only after handover` if your values pin an operator version: a plain Subscription with automatic approval can't hold one ([Operator versions](../guides/operators.md)).

??? info "Single-node or disconnected hub"
    Before you run the command above (or rerun it after): on a single node, add `availabilityConfig: Basic` to the hub's layer, in its existing `stack` map, and commit it. Red Hat requires it there; the default, `High`, runs extra replicas.

    ```yaml
    # values/clusters/<hub>.yaml
    stack:
      acm:
        config:
          availabilityConfig: Basic
      gitops: ...  # as the launcher wrote it
    ```

    On a disconnected hub, also pass the layer that sets `global.catalogSources`, such as `-f values/datacenters/<dc>.yaml`, before the hub's layer ([Disconnected clusters](../guides/disconnected.md#the-hub)).

## Install PolicyStack

??? info "Private repository: add a repository secret first"
    Without credentials Argo CD can't read the hub's file, and the bootstrap creates nothing ([Argo CD docs](https://argo-cd.readthedocs.io/en/stable/operator-manual/declarative-setup/#repositories)). Apply this with `oc apply -f -` and never commit it:

    ```yaml
    apiVersion: v1
    kind: Secret
    metadata:
      name: policystack-repo
      namespace: openshift-gitops
      labels:
        argocd.argoproj.io/secret-type: repository
    stringData:
      type: git
      url: https://github.com/<org>/<repo>.git  # (1)!
      username: <user>
      password: <token>  # (2)!
    ```

    1.  Must equal the `gitRepo` you pass below exactly: Argo CD matches credentials to a repository by URL.
    2.  A fine-grained personal access token with read-only Contents access to this repository.

!!! warning "No Application named `policystack` may exist yet"
    The bootstrap creates it in `openshift-gitops`. Rename or delete any earlier one first: `oc get applications.argoproj.io policystack -n openshift-gitops` must return `NotFound`.

Once `fleet/hubs/<hub>.yaml` is on the default branch, run the bootstrap command:

```sh
oc delete applicationset policystack-install -n openshift-gitops --cascade=foreground --ignore-not-found # (1)!
helm template policystack ./install --show-only templates/install.yaml \
  --set-string hubName=<hub> --set-string gitRepo=https://github.com/<org>/<repo>.git | oc apply -f - # (2)!
```

1.  Deletes an earlier `policystack-install` and waits until Argo CD has removed Application `policystack`; nothing else on the hub is deleted ([What Argo CD never deletes](../reference/install.md#what-argo-cd-never-deletes)). Without it, Application `policystack` can put the old `policystack-install` back over new values. On a new hub there is nothing to delete. Rerun both lines to change `hubName` or `gitRepo` ([Recover `policystack-install`](../reference/install.md#recover-policystack-install)).
2.  Renders one file and applies it: ApplicationSet `policystack-install`. It reads the hub's fleet file and generates Application `policystack`, which syncs the rest of `install/` from your repository. No Helm release is installed, and from now on `install/` changes reach the hub from Git.

Application `policystack` creates the ApplicationSets that turn fleet files into Applications, the `pstack` namespace that holds the Policies, the cluster secrets the ApplicationSets list clusters from, and the RBAC Argo CD needs to write Policies ([Objects](../reference/install.md#objects)). Verify; the first sync can retry once or twice while the new RBAC takes effect:

```sh
oc get applications.argoproj.io policystack -n openshift-gitops  # (1)!
# NAME          SYNC STATUS   HEALTH STATUS
# policystack   Synced        Healthy
oc get applicationsets -n openshift-gitops
# policystack, policystack-install, policystack-lifecycle
oc get secrets -n openshift-gitops -l argocd.argoproj.io/secret-type=cluster
# one secret per ManagedCluster, the hub included
```

1.  ACM installs a second `applications` kind, so use the full name.

No secret for the hub means it doesn't manage itself ([Prerequisites](#prerequisites)). Within about 6 minutes (the ApplicationSet polls Git every 3), every element under `stack/` gets an Application named `<element>-<hub>`. Each shows Synced and Healthy and renders nothing yet, because elements ship off. [Enable an element](first-cluster.md#enable-an-element) turns one on, for the hub too.

```sh
oc get applications.argoproj.io -n openshift-gitops | grep <hub>
# acm-<hub>      Synced   Healthy
# gitops-<hub>   Synced   Healthy
```

!!! failure "No Applications after 6 minutes"
    The usual causes are a hub file that isn't on the default branch or doesn't match `hubName`, and a missing or mismatched repository secret. Commands and the full cause table: [Troubleshooting the install](../reference/install.md#troubleshooting).

## Protect the repository

Until you add a ruleset, a direct push or a red PR changes what clusters run. Set one up once your [first cluster](first-cluster.md) works: [Required checks](../reference/ci.md#required-checks).

## Later: hand the operators over {#hand-the-operators-to-policystack}

Once the hub's Applications have stayed Synced and Healthy through a few changes, [hand the operators to PolicyStack](../guides/operators.md#hand-the-operators-to-policystack) so it can pin their versions. To remove PolicyStack: [Teardown](../reference/install.md#teardown).

Next: [First cluster](first-cluster.md).
