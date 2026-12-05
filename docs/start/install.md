# Installation

PolicyStack runs on the ACM hub: one ApplicationSet you apply from `install/` points the hub's Argo CD at your repository, Argo CD installs the rest of PolicyStack from Git, and ACM delivers the Policies Argo CD renders, hub objects that describe a cluster's configuration ([ACM policies in brief](../concepts/acm.md), [what it creates](#install-policystack)).

- An **element** is a Helm chart under `stack/` that turns settings for one product into Policies. Every element ships off except `upgrade`, which acts only when a fleet file sets `version` or `channel`.
- A **layer** is a values file under `values/` that turns elements on and configures them.
- A **fleet file**, `fleet/<cluster>.yaml`, enrolls one cluster and lists the layers it reads. The hub is itself a managed cluster, enrolled by `fleet/hubs/<hub>.yaml`.

You create your own repository with the launcher ([Create your repository](#create-your-repository)), which copies the framework and each element you want from an upstream release tag `vX.Y.Z` with [copier](https://copier.readthedocs.io), and records what it copied. Later, `mise run update` merges a newer release with your changes on a branch, for you to open as a PR ([Upgrading PolicyStack](../guides/upgrading.md)). After [First cluster](first-cluster.md), [How PolicyStack works](../concepts/overview.md) explains the full model.

1. [Check the prerequisites](#prerequisites)
2. [Create your repository](#create-your-repository)
3. [Add elements](#add-elements)
4. [Protect the repository](#protect-the-repository)
5. [Install the operators](#install-the-operators) (skip on a hub that already runs ACM)
6. [Add the hub's fleet file](#add-the-hubs-fleet-file)
7. [Install PolicyStack](#install-policystack)
8. [Hand the operators to PolicyStack](../guides/operators.md#hand-the-operators-to-policystack) (later, once the stack is proven)

Once [Create your repository](#create-your-repository) has made it, run every command from the root of your repository's clone, logged in to the hub as a cluster administrator.

| Placeholder | Meaning | Example |
|---|---|---|
| `<hub>` | The hub's name in PolicyStack (`hubName`). Every hub's own ManagedCluster is called `local-cluster`, so PolicyStack needs a unique name to pick the hub's files ([The hub](../concepts/architecture.md#the-hub)). Lowercase DNS label, at most 30 characters ([Naming limits](../concepts/policies.md#naming-limits)). | `hub-east` |
| `<org>/<repo>` | Your GitHub org and repository | `acme/fleet` |

!!! warning "Choose `hubName` once"
    Changing it deletes and recreates the hub's own Applications and Policies, and abandons the clusters this hub built until their fleet files name the new hub ([The hub](../concepts/architecture.md#the-hub)). Two active hubs with one `hubName` apply the same hub file and build the same clusters.

## Prerequisites

### The hub and your Git server

- An empty Git repository, private or public. Argo CD can read any Git server, but the CI checks, CODEOWNERS and rulesets below are GitHub-specific.
- Supported floors: ACM 2.16, OpenShift 4.20, OpenShift GitOps 1.18 ([Support](../reference/compatibility.md#support)). Cluster lifecycle has extra requirements ([Cluster lifecycle prerequisites](../guides/lifecycle.md#prerequisites)).
- The hub manages itself: MultiClusterHub self-management on, the ACM default. It creates the hub's ManagedCluster (`local-cluster` by default), which carries the `local-cluster` label. Without it the hub never picks up `fleet/hubs/<hub>.yaml`, gets no Applications and builds no clusters.
- A hub that already runs OpenShift GitOps must use its default Argo CD instance, `openshift-gitops`. The install chart creates its objects in that namespace and grants Policy rights to that instance's application controller; another instance has neither.
- The hub is not a passive DR hub. On a passive DR hub, install PolicyStack only at takeover ([Hub disaster recovery](../guides/lifecycle.md#hub-disaster-recovery)).

### Your workstation

Install these once, on the Linux or macOS machine you run every command from. A disconnected workstation takes step 1 from its own package repositories and the rest from a folder you carry in ([Workstation](../guides/disconnected.md#workstation)).

1.  git 2.43 or later, and make, from your OS's packages, and a git identity. make runs `mise run validate`; the launcher commits under your identity.

    ```sh
    sudo dnf install -y git make       # RHEL, Fedora
    sudo apt-get install -y git make   # Ubuntu, Debian
    xcode-select --install             # macOS: both come with the command line tools
    git --version                      # git version 2.43.0 or later
    git config --global user.name "Your Name"   # skip both if git already knows you
    git config --global user.email you@example.com
    ```

    Ubuntu 22.04 and Debian 12 ship an older git: take a newer one from their backports.

2.  [mise](https://mise.jdx.dev), which installs every other tool at the versions a release's `mise.toml` pins: uv and Python for the launcher, Go and Helm for `validate` and the install chart, and the linters your CI runs. Activating it in your shell puts those tools on your `PATH` whenever you are inside the repository, so `helm` below is the one `mise.toml` pins.

    ```sh
    curl https://mise.run | sh
    echo 'export PATH="$HOME/.local/bin:$PATH"' >> ~/.bashrc
    echo 'eval "$(mise activate bash)"' >> ~/.bashrc
    exec bash
    mise --version
    ```

    For zsh or fish, and other ways to install it: [Getting started with mise](https://mise.jdx.dev/getting-started.html).

3.  `oc`, logged in to the hub as a cluster administrator:

    ```sh
    curl -fsSL https://mirror.openshift.com/pub/openshift-v4/x86_64/clients/ocp/stable-4.20/openshift-client-linux.tar.gz \
      | tar -xz -C ~/.local/bin oc
    oc login https://api.<hub-domain>:6443
    oc auth can-i '*' '*' --all-namespaces   # yes
    oc get managedclusters -l local-cluster=true
    # NAME            HUB ACCEPTED   ...   AVAILABLE
    # local-cluster   true           ...   True
    ```

    Put your hub's OpenShift version in place of `4.20`: `oc` supports a cluster one minor version either side of its own. On arm64 or macOS, take the matching archive from the [OpenShift mirror](https://mirror.openshift.com/pub/openshift-v4/), or download `oc` from the hub's web console (**?** > **Command line tools**). The last command applies to a hub that already runs ACM. A new hub creates `local-cluster` in [Install the operators](#install-the-operators).

The launcher's first run downloads its Python packages from PyPI ([Launcher requirements](../reference/launcher.md#requirements)).

## Create your repository

Argo CD reads only your repository. Upstream ships no fleet files and no live configuration.

The launcher ships in every release, under `tools/policystack`. Your repository doesn't exist yet, so run the launcher straight from a release tag:

<!-- x-release-please-start-version -->

```sh
mise x uv@0.13 -- uvx --python 3.14 \
  --from 'git+https://github.com/PolicyStack/PolicyStack.git@v2.0.1#subdirectory=tools/policystack' \
  policystack install ~/<repo> # (1)!
```

1.  `mise x` runs uv without installing it for good, and uvx fetches the launcher from the tag in `--from` and runs it: nothing is cloned. The tag is any release from the [releases page](https://github.com/PolicyStack/PolicyStack/releases) (`git ls-remote --tags <url>` lists them on any Git server); the launcher installs whichever release you pick next, newest first. The first run downloads the launcher's Python packages, and Python 3.14 if uv finds none. `~/<repo>` must not be inside a Git work tree.

<!-- x-release-please-end -->

In a terminal, the launcher asks four things. Arrow keys move, space ticks, Enter confirms, and typing filters a list by name:

| Prompt | Lists | Pick |
|---|---|---|
| `Release` | Every release, newest first. A release upstream later found broken is shown with its reason and can't be picked ([Blocked releases](../reference/launcher.md#blocked-releases)) | The newest |
| `Elements` | Every element with its stability. The line under the list shows the highlighted element's description and what it needs. `acm`, `gitops` and `upgrade` are ticked and locked | What you want now. [Add elements](#add-elements) works later too |
| `Example values files` | Upstream's `values/`, each with the elements it turns on and those it only configures | None, or the ones that fit your clusters ([Example files](#example-files)) |
| `Hub name (hubName), for fleet/hubs/<hub>.yaml; empty: none` | Free text, checked as you type | Your `<hub>`. The launcher writes `fleet/hubs/<hub>.yaml` with `revision: main` into the first commit: the hub then reads `stack/` and `values/` from your `main` branch ([Revision](../reference/fleet.md#revision)). It also writes `values/clusters/<hub>.yaml`, the hub's own layer ([Add the hub's fleet file](#add-the-hubs-fleet-file)). Leave it empty to write both later |

It then prints what it will create and asks `Proceed?`. The same install without prompts, as a script would run it:

<!-- x-release-please-start-version -->

```sh
mise x uv@0.13 -- uvx --python 3.14 \
  --from 'git+https://github.com/PolicyStack/PolicyStack.git@v2.0.1#subdirectory=tools/policystack' \
  policystack install --to v2.0.1 --elements odf,loki --hub hub-east ~/fleet
```

```text
PolicyStack v2.0.1 into /home/me/fleet
  framework: install/, lifecycle/, lib/, tools/, CI, mise.toml
  elements: acm, gitops, loki, odf, storage-nodes, upgrade
    + storage-nodes needed by odf
  not added, named only by policies that ship disabled; POLICY011 fails once a cluster enables one: loki -> coo, loki -> logging
  hub fleet file: fleet/hubs/hub-east.yaml (revision: main)
  hub values file: values/clusters/hub-east.yaml (gitops instance and link off)
copying framework (1/7)
copying acm (2/7)
...
copying upgrade (7/7)
created /home/me/fleet: one commit on main, nothing pushed.
Next:
  1. cd /home/me/fleet && mise trust && mise install
  2. git remote add origin <your repository URL> && git push -u origin main
  3. protect the repository: https://policystk.io/<X.Y>/start/install/#protect-the-repository
  4. unless the hub already runs ACM, install the operators: https://policystk.io/<X.Y>/start/install/#install-the-operators
  5. private repository only, give Argo CD its secret: https://policystk.io/<X.Y>/start/install/#install-policystack
  6. oc delete applicationset policystack-install -n openshift-gitops --cascade=foreground --ignore-not-found && helm template policystack ./install --show-only templates/install.yaml --set-string hubName=hub-east --set-string gitRepo=<your repository URL> | oc apply -f -
  7. enroll a cluster: https://policystk.io/<X.Y>/start/first-cluster/
```

<!-- x-release-please-end -->

A `+` line is an element you didn't pick that the install adds, and why: `odf` waits on Policies of `storage-nodes` ([Dependencies](../reference/launcher.md#dependencies)). `not added` names elements that only optional policies wait on: once a layer turns such a policy on, CI fails with validator rule POLICY011 ([Validator rules](../reference/rules.md)) until you [add](#add-elements) the element.

`Next` is the rest of this page and [First cluster](first-cluster.md), in order. Each step that isn't a command links its section in the docs for the release you installed: `<X.Y>` is its major and minor, such as `1.1`, and `dev` for a prerelease. Step 6 is the bootstrap command from [Install PolicyStack](#install-policystack), joined into one line. With no hub name (`--hub ''`, an empty answer, or no `--hub` and no terminal to ask in), neither hub file is written: a new step 2, `write fleet/hubs/<hub>.yaml and values/clusters/<hub>.yaml, and commit them`, linking [Add the hub's fleet file](#add-the-hubs-fleet-file), comes before the push, and the bootstrap, now step 7, reads `--set-string hubName=<hub>`. The hub file goes first because the bootstrap reads it from your default branch and creates nothing until it is there. If anything fails, or you press Ctrl-C, the directory is removed and you can run it again. Every summary line, flag and refusal: [install](../reference/launcher.md#install).

Next steps 1 and 2: trust its `mise.toml`, install the tools it pins, and push it. Without a hub name, write and commit the hub's files before you push ([Add the hub's fleet file](#add-the-hubs-fleet-file)). From here on, run the launcher from your repository with `mise run ps`.

```sh
cd ~/<repo> && mise trust && mise install
git remote add origin https://github.com/<org>/<repo>.git
git push -u origin main
```

You now have the framework (`install/`, `lifecycle/`, `lib/`, `tools/`, the CI workflows and hooks, `mise.toml`, the root `values.yaml`), one directory per element under `stack/`, and a `.copier-answers.yml` at the root and in each element, which records the release copied there:

<!-- x-release-please-start-version -->

```yaml title=".copier-answers.yml"
# Changes here will be overwritten by Copier; NEVER EDIT MANUALLY
_commit: v2.0.1
_src_path: https://github.com/PolicyStack/PolicyStack.git
element: ''
```

<!-- x-release-please-end -->

`mise run update` reads `_commit` to know what to merge. The validator, the checker that `mise run validate` and CI run on your repository ([Validation](../develop/validation.md)), reads it too: its rule POLICY052 checks that each fleet file's `revision` is on a release this framework can render, and POLICY061 that no element is newer than the framework ([Validator rules](../reference/rules.md)). Never edit it by hand ([Answers files](../guides/upgrading.md#answers-files)).

Left out: everything that stays upstream, such as the docs, the upstream README and CODEOWNERS, and the example `values/` files you didn't pick. Who owns each path from here on: [The repository](../concepts/overview.md#the-repository).

To try a release candidate: [Release candidates](../reference/launcher.md#release-candidates). To create the repository with copier alone: [Without the launcher](../reference/launcher.md#without-the-launcher). On a workstation without internet access: [Workstation](../guides/disconnected.md#workstation).

### Example files

A picked example file is copied into your `values/` and is yours from then on: updates never merge into it. It turns its elements on as soon as a fleet file lists it, so read it first ([Example files](../concepts/values.md#example-files)). Two kinds fit a new repository:

- `values/topologies/single-node.yaml`, for single-node clusters and hubs. It turns no element on; it sets only what an element needs on one node once a layer enables it ([Topology layers](../concepts/values.md#topology-layers)).
- `values/profiles/platform.yaml`, a working platform: six operators that need no Secret, disk or StorageClass first, `cert-manager`, `eso`, `nfd`, `node-maintenance`, `coo` and `logging`. Its header says what each does with its defaults, and names `compliance` and `user-monitoring` as the next step once the cluster has a default StorageClass. On a hub, `acm` and `gitops` manage the ACM and Argo CD that deliver PolicyStack, so the profile leaves them off until [handover](../guides/operators.md#hand-the-operators-to-policystack) ([Platform profile](../concepts/values.md#platform-profile)).

`install` also copies every element a picked file names under `stack`, turned on (`+ cert-manager enabled by values/profiles/platform.yaml`) or only configured (`+ image-registry configured by values/topologies/single-node.yaml`), because POLICY035 fails a key for an element your repository doesn't have.

## Add elements

Each element is copied on its own into `stack/<element>/`, with its own `.copier-answers.yml`. Every repository has `acm`, `gitops` and `upgrade`: [Install the operators](#install-the-operators) reads the first two, and `upgrade` applies a fleet file's `version` and `channel`. To add another later, from your repository's root:

<!-- x-release-please-start-version -->

```sh
mise run ps -- add local-storage # (1)!
```

1.  Without a name it lists the elements you don't have. It commits on the branch you are on, as `feat: add local-storage (v2.0.1)`, so open a PR for it like any other change.

```text
add at v2.0.1 (your framework release)
  elements: local-storage
copying local-storage (1/1)
committed; nothing pushed
```

<!-- x-release-please-end -->

`add` copies at your framework's `_commit`, with every element the new one depends on ([Dependencies](../reference/launcher.md#dependencies)). An element may be older than your framework, never newer: a newer one may need framework code you don't have, and POLICY061 fails it. So `add` refuses an element that first ships in a later release, and names the release to update the framework to first ([Framework updates](../guides/upgrading.md#framework-updates)).

Each element is stable or preview, shown in the picker and at the top of its `README.md`, which also lists its settings. A preview element may change incompatibly in a framework minor ([Element stability](../reference/compatibility.md#element-stability)). Elements you write yourself also go under `stack/`, without an answers file ([Writing an element](../develop/elements.md)).

## Protect the repository

1.  Protect `fleet/`. A fleet file decides which revision and layers a cluster reads, and a fleet file with `hub:` and `state: absent` makes the hub delete that cluster ([Cluster lifecycle](../concepts/lifecycle.md)). Clusters pinned to a branch also take every merge to `values/` and `stack/` on that branch, so if production follows `main`, own those paths too, or pin production to tags ([Rolling out changes](../guides/rollout.md#choosing-a-pin)). Write your own `CODEOWNERS`:

    ```text
    # .github/CODEOWNERS
    /fleet/ @<org>/<team>
    ```

    The team needs write access to the repository. To protect only production, own `/fleet/prod-*.yaml` and `/fleet/hubs/` instead.

2.  Add a ruleset on the default branch (**Settings > Rules > Rulesets**). Without one nothing blocks a merge:

    - Require a pull request with code owner review.
    - Require the status checks `ci` and `pr-title`. Type each name into **Add checks** and add it: the list suggests only checks that have already run, and none has yet.
    - Block force pushes and deletion.

    These checks run on every PR ([CI workflows](../reference/ci.md), [Validator rules](../reference/rules.md)):

    | Check | What it does for you |
    |---|---|
    | `ci` | Runs the lint hooks from `.pre-commit-config.yaml` (a hook that rewrites a file fails and prints the diff) and the [validator](../develop/validation.md). The validator renders every fleet cluster the way Argo CD will and checks the result, each fleet file and its `revision` (POLICY050, POLICY052), and every values key (POLICY035). |
    | `pr-title` | The PR title must be a Conventional Commit, such as `feat: enable gitops on prod-east-1`. |
    | Render Diff | On PRs to the default branch, comments the Policies each fleet cluster gains, loses or changes. It only reports and never blocks. |

!!! warning "Label rights change what clusters run"
    Anyone who can label ManagedClusters or edit the cluster Secrets in `openshift-gitops` can switch a cluster to another fleet file. Keep both rights to hub admins ([Labels](../reference/fleet.md#labels)).

## Install the operators

The operators run as this step installs them until you hand them to PolicyStack. That handover turns on the `acm` and `gitops` elements, whose Policies then manage the Subscriptions and the MultiClusterHub as they manage any other operator ([Hand the operators to PolicyStack](../guides/operators.md#hand-the-operators-to-policystack)). It comes later, once the stack is proven.

=== "New hub"

    Installs ACM and OpenShift GitOps and creates the MultiClusterHub. The chart renders a Namespace, OperatorGroup and Subscription for each operator (ACM on channel `release-2.17`, GitOps on `latest`, both with automatic approval) plus the MultiClusterHub. These are the same names and specs the `acm` and `gitops` elements enforce, so handover later adopts them in place. `helm template | oc apply` leaves no Helm release, so after handover only the elements own these objects.

    The last `-f` is the hub's own layer, `values/clusters/<hub>.yaml`, which the launcher wrote, or you did at [Add the hub's fleet file](#add-the-hubs-fleet-file). Settings for the operators you put there now are the ones handover enforces later.

    ```sh
    until helm template install/operators -f stack/acm/values.yaml -f stack/gitops/values.yaml \
          -f values/clusters/<hub>.yaml | oc apply -f - && oc get argocd/openshift-gitops -n openshift-gitops; do sleep 30; done
    ```

    The first passes fail with `no matches for kind "MultiClusterHub"` until ACM registers its CRD. The loop ends once the GitOps operator has created its default Argo CD instance, `openshift-gitops`. If it never ends, stop it and read the `oc` error. The usual cause is an unreachable catalog:

    ```sh
    oc get packagemanifest advanced-cluster-management openshift-gitops-operator -n openshift-marketplace
    ```

    `NotFound` means the `redhat-operators` catalog isn't reachable. On a disconnected hub, pass the `global.catalogSources` layer (below).

    Verify. The MultiClusterHub takes about 10 minutes:

    ```sh
    oc wait mch/multiclusterhub -n open-cluster-management --for=jsonpath='{.status.phase}'=Running --timeout=20m
    # multiclusterhub.operator.open-cluster-management.io/multiclusterhub condition met
    oc wait argocd/openshift-gitops -n openshift-gitops --for=jsonpath='{.status.phase}'=Available --timeout=10m
    # argocd.argoproj.io/openshift-gitops condition met
    ```

    The chart installs the newest version in each channel. It fails with `versions and upgradeApproval pins apply only after handover` if the values you pass pin a version, because a plain Subscription with automatic approval can't hold one. Pin after handover ([Operator versions](../guides/operators.md)).

    ??? info "Single node or disconnected hub"
        Add the `acm` setting to the hub's layer, in its existing `stack` map:

        ```yaml
        # values/clusters/<hub>.yaml
        stack:
          acm:
            config:
              availabilityConfig: Basic  # (1)!
          gitops: ...                    # as the launcher wrote it
        ```

        1.  Single replicas. Red Hat requires it on a single node hub; on a lab hub it saves resources. The default is `High`.

        Run the command above and commit the file. At handover the `acm` element enforces `availabilityConfig` on the MultiClusterHub, and without it switches the hub to `High`.

        If you copied `values/topologies/single-node.yaml`, it sets the same key: pass `-f values/topologies/single-node.yaml` before the hub's layer instead, and list it in the [hub's fleet file](#add-the-hubs-fleet-file).

        On a disconnected hub, also pass the layer that sets `global.catalogSources`, which points each Subscription at your mirrored catalog, such as `-f values/datacenters/<dc>.yaml` before the hub's layer ([Disconnected clusters](../guides/disconnected.md#the-hub)).

=== "Hub that already runs GitOps"

    Common on clusters that came with OpenShift GitOps, such as demo environments. The chart always renders both operators, so first match it to the GitOps you have. Otherwise it adds a second OperatorGroup next to yours, and OLM marks the running GitOps operator `Failed` with `TooManyOperatorGroups` and stops upgrading it.

    1.  Run step 1 of [Existing hub: check compatibility](../guides/operators.md#existing-hub-check-compatibility) and compare the result with its table.
    2.  Write the fix into `values/clusters/<hub>.yaml`, the layer handover uses later ([Enable the elements](../guides/operators.md#enable-the-elements)), merged into the `stack.gitops` map the launcher wrote. Most installs differ only in the OperatorGroup name, such as `openshift-gitops-operator-og`:

        ```yaml
        # values/clusters/<hub>.yaml
        stack:
          gitops:
            operatorPolicies:
              gitops:
                operatorGroup:
                  name: openshift-gitops-operator-og
        ```

        Add `stack.acm.config.availabilityConfig: Basic` here for a single node hub (below).
    3.  Run the New hub command. `oc apply` updates your GitOps objects in place and adds ACM.

    If GitOps runs in another namespace, its Subscription name differs from the package name, or its Subscription uses a catalog other than `redhat-operators`, leave it alone and render ACM only:

    ```sh
    until helm template install/operators -f stack/acm/values.yaml -f stack/gitops/values.yaml \
          -f values/clusters/<hub>.yaml --set stack.gitops.operatorPolicies.gitops=null | oc apply -f -; do sleep 30; done
    ```

    Leave the `gitops` element off at handover in that case.

=== "Hub that already runs ACM and GitOps"

    Skip this step. Your operators keep running as they are. Run the [compatibility checks](../guides/operators.md#existing-hub-check-compatibility) before enabling the `acm` or `gitops` element.

    If only ACM runs, install GitOps from OperatorHub following the Red Hat docs (namespace `openshift-gitops-operator`, channel `latest`). Don't run this chart: it renders both, and would create a second Subscription for ACM.

## Add the hub's fleet file

A fleet file enrolls a cluster: Argo CD reads it from the default branch, and it names the `revision` (branch, tag or SHA) at which `stack/` and `values/` are read, plus the values layers the cluster gets ([Fleet files](../concepts/overview.md#fleet-files)). The hub reads `fleet/hubs/<hub>.yaml`, never `fleet/<cluster>.yaml`. The hub's file also starts PolicyStack: the bootstrap command in [Install PolicyStack](#install-policystack) reads it from the default branch and creates nothing until it is there.

Start with a file that lists no layers:

```yaml
# fleet/hubs/<hub>.yaml
revision: main  # (1)!
```

1.  A branch the cluster follows, or a tag or SHA it stays on ([Revision](../reference/fleet.md#revision)). Name your default branch if it isn't `main`.

Next to it goes the hub's own layer, `values/clusters/<hub>.yaml`. The hub reads it last without the fleet file listing it, and it is the only place for settings no other cluster gets ([Hub file](../reference/fleet.md#hub-file)). It starts with one setting, which changes nothing until handover turns `gitops` on:

```yaml
# values/clusters/<hub>.yaml
stack:
  gitops:
    policies:
      instance:
        enabled: false  # (1)!
      link:
        enabled: false  # (2)!
```

1.  `instance` manages the Argo CD instance that delivers PolicyStack. Never let PolicyStack reconcile it: a bad value there breaks the path that delivers the fix.
2.  The console link to that instance. It depends on `instance`, so left on it would stay Pending.

If you gave the launcher a hub name, it wrote both files into the first commit, which your first push put on the default branch. Check that the file names match the `hubName` you bootstrap with: under another name the hub reads no file and nothing is installed. If you picked `values/clusters/<hub>.yaml` as an example file, the launcher kept your copy: add the `gitops` block to it. Otherwise write both files now and commit them to the default branch: a plain commit before your first push, a PR once the repository is protected.

A hub file may also set `installRevision`, a tag or SHA of your repository that pins the `install/` this hub runs. Leave it out for now: the hub then follows the default branch ([Hub file](../reference/fleet.md#hub-file)).

## Install PolicyStack

??? info "Private repository: add a repository secret first"
    Argo CD needs credentials to read a private repo ([Argo CD docs](https://argo-cd.readthedocs.io/en/stable/operator-manual/declarative-setup/#repositories)). Without them the bootstrap can't read the hub's file and creates nothing.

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
      url: https://github.com/<org>/<repo>.git
      username: <user>
      password: <token>  # (1)!
    ```

    1.  A fine-grained personal access token with read-only Contents access to this one repository.

    Apply it with `oc apply -f -`. Never commit it. Argo CD matches credentials to a repository by URL, so `url` must equal the `gitRepo` you pass below exactly.

!!! warning "No Application named `policystack` may exist yet"
    The bootstrap creates Application `policystack` in `openshift-gitops`. If you already have one, such as a hand-made Application from an earlier setup, rename or delete it first. `oc get applications.argoproj.io policystack -n openshift-gitops` must return `NotFound`.

Once `fleet/hubs/<hub>.yaml` is on the default branch ([Add the hub's fleet file](#add-the-hubs-fleet-file)), run the bootstrap command:

```sh
oc delete applicationset policystack-install -n openshift-gitops --cascade=foreground --ignore-not-found
helm template policystack ./install --show-only templates/install.yaml \
  --set-string hubName=<hub> --set-string gitRepo=https://github.com/<org>/<repo>.git | oc apply -f -
```

Both values are required. The second line renders one file, `install/templates/install.yaml`, and applies it: `helm` is only the template engine here, and no Helm release is installed. That file is ApplicationSet `policystack-install`. It holds both values, reads `fleet/hubs/<hub>.yaml` and generates one Application, `policystack`, which syncs the rest of `install/` from your repository: at the hub file's `installRevision`, or at the default branch without one. From then on, `install/` changes reach the hub from Git ([Install chart](../guides/upgrading.md#install-chart)).

The first line deletes the `policystack-install` left by an earlier run, if there is one, and waits until Argo CD has removed Application `policystack` with it. On a new hub there is nothing to delete. It never deletes anything else, because Argo CD never deletes an `install/` object ([What Argo CD never deletes](../reference/install.md#what-argo-cd-never-deletes)). Rerun both lines to change `hubName` or `gitRepo`, to recover from a bad `install/` commit ([Recover `policystack-install`](../reference/install.md#recover-policystack-install)), or on the new hub at a DR takeover. Without the first line, Application `policystack` can put the old `policystack-install` back before Argo CD picks up the new values.

Application `policystack` creates ([Install chart](../reference/install.md)):

| Object | Why |
|---|---|
| ApplicationSet `policystack-install`, Application `policystack` | From the command above. The Application syncs `install/`, `policystack-install` included, and never deletes what it created. |
| ApplicationSet `policystack` | One Application per element per cluster, named `<element>-<cluster>`. Each renders the element's Policies into `pstack`. |
| ApplicationSet `policystack-lifecycle` | One Application per cluster this hub builds. Creates nothing until a fleet file sets `hub: <hub>` ([Cluster lifecycle](../concepts/lifecycle.md)). |
| Namespace `pstack` | Holds the Policies. |
| GitOpsCluster `argo-acm-importer-global`, Placement `global` | Create the Argo CD cluster secret for every ManagedCluster ([Cluster secrets](../concepts/architecture.md#cluster-secrets)). |
| ManagedClusterSetBinding `global` | A Placement chooses only from cluster sets bound into its namespace. Binds ACM's built-in set of every ManagedCluster into `openshift-gitops` and `pstack`. |
| ClusterRole and binding `openshift-gitops-policy-admin` | Let Argo CD manage Policies, Placements, PlacementBindings and the two ManagedClusterSetBindings. |

Verify. The first sync can retry once or twice while the new ClusterRole takes effect:

```sh
oc get applications.argoproj.io policystack -n openshift-gitops  # (1)!
# NAME          SYNC STATUS   HEALTH STATUS
# policystack   Synced        Healthy
oc get applicationsets -n openshift-gitops
# NAME                    AGE
# policystack             1m
# policystack-install     2m
# policystack-lifecycle   1m
oc get secrets -n openshift-gitops -l argocd.argoproj.io/secret-type=cluster
# one secret per ManagedCluster, including the hub
```

1.  ACM installs a second `applications` kind, so use the full name.

No secret for the hub means it doesn't manage itself ([Prerequisites](#prerequisites)).

??? info "Objects that already exist"
    Hubs set up with the ACM GitOps guide often have ManagedClusterSetBinding `global` in `openshift-gitops` and ClusterRole and ClusterRoleBinding `openshift-gitops-policy-admin`. Application `policystack` adopts them: it applies the chart's fields over theirs and manages them from then on. No flag is needed.

Within about 6 minutes of the bootstrap (the ApplicationSet polls Git every 3 minutes), every directory under `stack/` gets an Application named `<element>-<hub>`, one per element you copied. Each shows Synced and Healthy and renders nothing, because every element ships off except `upgrade`, which acts only when a fleet file sets `version` or `channel`. The exception is a `values/clusters/<hub>.yaml` you copied as an example: the hub reads it without it being listed, so its elements apply at once.

```sh
oc get applications.argoproj.io -n openshift-gitops | grep <hub>
# acm-<hub>      Synced   Healthy
# gitops-<hub>   Synced   Healthy
# ...
```

??? failure "No Applications after 6 minutes"
    Read `policystack-install` first, then the ApplicationSet that creates the element Applications:

    ```sh
    oc get applicationset policystack-install -n openshift-gitops \
      -o jsonpath='{.status.conditions[?(@.type=="ErrorOccurred")].message}'
    oc get applications.argoproj.io policystack -n openshift-gitops \
      -o jsonpath='{range .status.conditions[*]}{.type}: {.message}{"\n"}{end}'
    oc get applicationset policystack -n openshift-gitops \
      -o jsonpath='{.status.conditions[?(@.type=="ErrorOccurred")].message}'
    ```

    | Cause | Symptom |
    |---|---|
    | Hub file missing, not on the default branch, or named other than `hubName` | No Application `policystack` and no error. Nothing happens. |
    | Repository secret missing, or its `url` differs from `gitRepo` | Error on `policystack-install`: authentication required, or repository not found. No Application `policystack`. |
    | An Application `policystack` existed before the bootstrap | Error on `policystack-install`, or `policystack-install` replaced that Application's spec with its own. Rename yours and rerun the bootstrap. |
    | `installRevision` doesn't resolve | `ComparisonError` on Application `policystack`. Nothing on the hub changes until you fix the hub file. |
    | `installRevision` on a commit from before PolicyStack 2.0 | Application `policystack` syncs that commit's `install/`, which has no `policystack-install`, so it shows `policystack-install` as OutOfSync (requires pruning). The older ClusterRole lacks the ManagedClusterSetBinding rules, and self-heal removes them from the hub. Move `installRevision` to a later commit. CI fails both `installRevision` cases (POLICY052). |
    | AppProject `default` is restricted | `... is not permitted in project default` on Application `policystack` ([AppProject `default`](../reference/install.md#objects)). |
    | The Argo CD instance sets `defaultClusterScopedRoleDisabled: true` | Application `policystack` can't create Namespace `pstack` or the ClusterRole: forbidden ([Argo CD's own permissions](../reference/install.md#objects)). |
    | YAML error, no `revision`, or a revision that doesn't exist | Error on `policystack`. No cluster on this hub gets Application changes until it is fixed ([One bad fleet file stops the hub](../concepts/overview.md#one-bad-fleet-file-stops-the-hub)). |
    | Hub doesn't manage itself | No hub cluster secret ([Prerequisites](#prerequisites)). |

### Turn elements on

Turn elements on through layers. A layer sets `stack.<element>.enabled`; the key is the element name in camelCase ([Enable an element](first-cluster.md#enable-an-element)). The element must be in `stack/`: if you didn't pick `cert-manager` or the platform profile, run `mise run ps -- add cert-manager` first, or CI fails the key with POLICY035:

```yaml
# values/environments/<env>.yaml
stack:
  certManager:
    enabled: true
```

List each layer under `valueFiles`, lowest precedence first ([Order](../concepts/values.md#order)). A hub file lists shared layers only; hub-only settings go in `values/clusters/<hub>.yaml`, read last without being listed ([Hub file](../reference/fleet.md#hub-file)):

```yaml
# fleet/hubs/<hub>.yaml
revision: main
valueFiles:
  - environments/<env>.yaml      # (1)!
  - topologies/single-node.yaml  # (2)!
  - profiles/platform.yaml       # (3)!
```

1.  The layer above, shared with every cluster of that environment that lists it.
2.  Only on a single-node hub, if you copied it ([Topology layers](../concepts/values.md#topology-layers)).
3.  If you copied it: the six platform operators in [Example files](#example-files), `cert-manager` among them, so with it the layer above adds nothing. Leave it out to turn elements on one at a time.

!!! warning "Listed layers apply at once, with `enforce`"
    Every shipped element enforces by default, so the hub changes as soon as the PR merges. If you copied a layer from upstream's examples ([Example files](../concepts/values.md#example-files)), read it first: they turn elements on. Or put `global.remediationAction: inform` in `values/clusters/<hub>.yaml` to report without changing anything ([Dry run](../guides/rollout.md#dry-run)).

Every `valueFiles` entry must exist at the revision. Argo CD skips a missing file silently, but CI fails the PR:

```text
error POLICY050 invalid fleet file: valueFiles "environments/prod.yaml": not a file under values/
error POLICY052 revision "main" has no values/environments/prod.yaml, which Argo CD skips
```

Commit the layer in the same PR, or leave the entry out until you need it.

Check the Policies the hub got and whether they comply. The Policies Argo CD syncs from Git (root Policies) are in `pstack`. ACM copies each (a replicated Policy) into the namespace of the hub's ManagedCluster, which carries the per-cluster compliance ([Check compliance](first-cluster.md#check-compliance)). Both are empty until a layer enables an element:

```sh
oc get policies.policy.open-cluster-management.io -n pstack
oc get policies.policy.open-cluster-management.io -n local-cluster
```

Managed clusters follow the same pattern with `fleet/<cluster>.yaml` ([First cluster](first-cluster.md)).

## Later: hand the operators over {#hand-the-operators-to-policystack}

Once the hub's Applications have stayed Synced and Healthy through a few changes, and after [First cluster](first-cluster.md), you can [hand the operators to PolicyStack](../guides/operators.md#hand-the-operators-to-policystack).

To remove PolicyStack from a hub: [Teardown](../reference/install.md#teardown).

Next: [First cluster](first-cluster.md).
