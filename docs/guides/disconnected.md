# Disconnected clusters

A disconnected cluster can't reach the internet. PolicyStack normally pulls from five places there, and each is replaced by something you run at the site:

| Normally reached | By | Disconnected replacement | Set up |
|---|---|---|---|
| GitHub | Argo CD on the hub, CI, the launcher | Internal Git. policy-library is in your repository (`lib/`), so Git is all Argo CD reads | [Workstation](#workstation), [Before you start](#before-you-start) |
| Container images and operator catalogs | Every cluster | oc-mirror's mirror sets and CatalogSources, applied by the `disconnected` element; `global.catalogSources` points every operator at the mirrored catalog | [Site layer](#site-layer) |
| Public certificate authorities | Every cluster | Your mirror registry's and internal servers' CAs, applied by the `disconnected` element | [Site layer](#site-layer) |
| Red Hat's upgrade graph | Every cluster's Cluster Version Operator (CVO) | Your OpenShift Update Service (OSUS), run by the `update-service` element | [Update Service](#update-service) |
| Release images and RHCOS ISOs on quay.io and mirror.openshift.com | The hub, for clusters it builds | `install.releaseRepository` and per-engine mirror settings | [Clusters the hub builds](#clusters-the-hub-builds) |

[oc-mirror v2](https://docs.redhat.com/en/documentation/openshift_container_platform/latest/html/disconnected_environments/mirroring-in-disconnected-environments) copies release images and operator catalogs into your registry and writes the objects that point clusters at it into `working-dir/cluster-resources/`. You run it; PolicyStack applies its output. A **site layer** is the [values layer](../concepts/values.md) holding one datacenter's mirror data, such as `values/datacenters/dc2.yaml`, listed in the fleet file of every cluster at the site. A **hosted** cluster's control plane runs as pods on the hub, described by a hub HostedCluster object; any other cluster is **standalone**.

Order of work: [workstation](#workstation), [mirror](#what-to-mirror), [Git](#git-and-the-hubs-argo-cd), [site layer](#site-layer), [hub](#the-hub), then spokes.

## Workstation

The workstation you run the launcher and `validate` from needs what [Installation](../start/install.md) downloads: upstream's Git repository, the tools mise installs (the validator among them) and the launcher's Python packages. Collect them into one folder on a connected machine with the same OS and CPU architecture (most are binaries), after [Your workstation](../start/install.md#your-workstation) steps 1 and 2:

<!-- x-release-please-start-version -->

```sh
mkdir ~/ps-offline && cd ~/ps-offline
git clone --mirror https://github.com/PolicyStack/PolicyStack.git
git -C PolicyStack.git archive v2.0.1 mise.toml tools/policystack | tar -x # (1)!
cp "$(command -v mise)" .
export MISE_DATA_DIR=$PWD/mise-data UV_CACHE_DIR=$PWD/uv-cache
./mise trust mise.toml && ./mise install # (2)!
./mise x -- uv sync --project tools/policystack
curl -fsSL https://mirror.openshift.com/pub/openshift-v4/x86_64/clients/ocp/stable-4.20/openshift-client-linux.tar.gz \
  | tar -xz oc # (3)!
```

1.  The files that name what to download, from the release you will install or a [release candidate](../reference/launcher.md#release-candidates).
2.  Downloads every tool `mise.toml` pins into `mise-data`, including the validator: the release's prebuilt `policystack-validator_<os>_<arch>` binary, not Go source. `mise.toml` and the launcher stay in the folder for the first run on the site. The folder ends up at roughly 500 MB, most of it Python, Helm, `oc` and the validator.
3.  `oc` for Linux on x86_64, for a 4.20 hub: match your hub's version.

<!-- x-release-please-end -->

Carry `~/ps-offline` to your home directory on the site machine, install git and make from your OS's package repositories ([Your workstation](../start/install.md#your-workstation) step 1; the folder replaces steps 2 and 3), then:

```sh
git -C ~/ps-offline/PolicyStack.git push --mirror https://git.example.internal/mirrors/PolicyStack.git # (1)!
git config --global url."https://git.example.internal/mirrors/PolicyStack.git".insteadOf \
  https://github.com/PolicyStack/PolicyStack.git # (2)!
cat >> ~/.bashrc <<'EOF'
export PATH=~/ps-offline:$PATH MISE_DATA_DIR=~/ps-offline/mise-data MISE_OFFLINE=1 \
  UV_CACHE_DIR=~/ps-offline/uv-cache UV_OFFLINE=1
eval "$(mise activate bash)"
EOF
exec bash # (3)!
oc login https://api.<hub-domain>:6443
```

1.  An empty repository on your Git server, which now holds upstream's releases. Only the launcher reads it, never Argo CD.
2.  Sends every fetch of upstream to your mirror. It must be `--global`: the launcher and copier fetch outside your repository. Keep passing the GitHub URL, never the mirror, as `--src`, so your answers files record the GitHub URL.
3.  mise and uv now read everything from the folder and never reach the network.

[Create your repository](../start/install.md#create-your-repository) fetches the launcher with uvx, which needs the network. On the site, run the launcher you carried in instead; every flag of [install](../reference/launcher.md#install) works:

```sh
cd ~/ps-offline && mise trust && mise run ps -- install ~/<repo> # (1)!
```

1.  Give an absolute path outside `~/ps-offline`: mise runs the task from there.

For each new release, repeat the connected steps into a fresh folder and both site steps: the mirror brings the new tags, the folder any tool the release pins. Every other command in Installation and [Upgrading PolicyStack](upgrading.md) works unchanged.

!!! tip "Sites with an internal mirror of GitHub releases"
    The validator's version moves with every release, so every release needs a new folder. If your artifact repository mirrors GitHub release downloads under the same paths, mise can fetch the validator from it instead. mise downloads it from a fixed URL, `https://github.com/PolicyStack/PolicyStack/releases/download/v<version>/`, with no GitHub API call and no token, and its [`url_replacements`](https://mise.jdx.dev/url-replacements.html) setting rewrites the start of every URL it requests:

    ```sh
    export MISE_URL_REPLACEMENTS='{"https://github.com/":"https://mirror.example.internal/github/"}'
    ```

    Or permanently, in `~/.config/mise/config.toml`:

    ```toml
    [settings.url_replacements]
    "https://github.com/" = "https://mirror.example.internal/github/"
    ```

    Mirror each release's `policystack-validator_<os>_<arch>` binaries (`linux` and `darwin`, `amd64` and `arm64`), or only the platforms your workstations and runners use. Mirror its `SHA256SUMS` too if you pin checksums with `mise lock` ([`mise.toml`](https://github.com/PolicyStack/PolicyStack/blob/main/mise.toml) says how): `mise install` alone doesn't read it. Leave `MISE_OFFLINE` unset on machines that use the mirror, or mise never contacts it. Tools already in `mise-data` are not downloaded again; any tool the release pins that is not in `mise-data` is fetched from its own URL, rewritten only if a replacement matches it.

## Before you start

### What to mirror

The mirrored catalog must hold every package, at the channel, that the elements you enable subscribe to; otherwise that element's `install` OperatorPolicy stays NonCompliant with no operator found in the channel. The validator's `imageset` command renders every element your fleet files enable, as Argo CD would, and writes the whole ImageSetConfiguration. From the repository root:

```sh
policystack-validator imageset > imageset-config.yaml # (1)!
policystack-validator imageset acm-dc2 prod-west-1 prod-west-2 > imageset-config.yaml # (2)!
```

1.  Every fleet file in `fleet/` and `fleet/hubs/`.
2.  Only the clusters this mirror serves, hub included. A name matches `fleet/<name>.yaml` and `fleet/hubs/<name>.yaml`; `--fleet-dir` reads another directory.

Every fleet file needs `version` or `channel`, because the OpenShift minor tags the catalogs. The hub's [starter file](../start/install.md#add-the-hubs-fleet-file) has neither, so add one before running `imageset`, and merge the same file later ([The hub](#the-hub), step 5):

- **Hub not installed yet:** `version: <x.y.z>`, the release you will install. Only `version` adds a release to the image set.
- **Hub already installed:** `channel: stable-<minor>`, the channel it runs on. A `version` also mirrors that release, and upgrades the hub if newer than what it runs.

!!! note "The hub then shows an upgrade Policy"
    The `upgrade` element ships enabled, so once that file merges it enforces `channel` and upgrades to a newer `version` ([OpenShift upgrades](upgrades.md#the-upgrade-element)). On a hub already on that channel and release it changes nothing.

Hub files always get ACM, MCE and GitOps: the bootstrap installs ACM and GitOps from the mirror before their elements are on ([Hand the operators to PolicyStack](operators.md#hand-the-operators-to-policystack)), so `imageset` renders each hub file a second time with both on, taking channels from the hub's layers. The bootstrap reads only element defaults and the site layer, so if a hub layer changes the `acm` or `gitops` channel, also pass the default channel as `--package`.

| Output | From |
|---|---|
| `platform.channels` | Each fleet file's `channel`, `stable-<minor>` when unset, with `minVersion` and `maxVersion` the lowest and highest `version` on it. No `version` anywhere means no `platform` section. |
| `platform.graph` | `true`, for your OSUS. |
| `operators[].catalog` | The catalog each OperatorPolicy names before `global.catalogSources` renames it (`redhat-operators` becomes `registry.redhat.io/redhat/redhat-operator-index`), tagged with the cluster's OpenShift minor from `version`, else `channel`. Clusters on two minors get two catalogs. |
| `packages` | Every OperatorPolicy except `mustnothave` ones, plus the hub packages, with its channel, also written as `defaultChannel` because oc-mirror rejects a catalog whose listed channels leave out its default. Pins ([Pinning](operators.md#pinning)) become `minVersion` and `maxVersion`, without `maxVersion` while any cluster leaves the operator unpinned. No channel: oc-mirror takes the head of every channel. |
| `multicluster-engine` | Added beside each `advanced-cluster-management` channel, at the channel the MultiClusterHub operator subscribes MCE to ([pairing](https://github.com/stolostron/multiclusterhub-operator/blob/release-2.17/pkg/multiclusterengine/multiclusterengine.go)): `release-2.16` pairs with `stable-2.11`, `release-2.17` with `stable-2.17`. For an ACM channel without a known pairing it warns on stderr and leaves MCE out: read the channel from that file and pass `--package multicluster-engine:<channel>`, which always replaces the derived one. |

It exits 1 with only the error when a fleet file is invalid or sets neither `version` nor `channel`, an element fails to render, an OperatorPolicy holds an ACM template, a pin doesn't end in an `x.y.z` version, or a package is subscribed without a channel and also pinned or subscribed with one. A package from a catalog OpenShift doesn't ship is left out and named in a comment at the top: add that catalog by hand.

Add by hand what the render can't see:

- **Packages no element names**, such as `amq-streams` that Global Hub installs, or `ocs-operator` and `mcg-operator` that ODF pulls in. Take the list from the product's disconnected docs and pass each as `--package <name>[:<channel>]`; it joins `redhat-operators` at every minor.
- **Architectures.** oc-mirror mirrors `amd64` unless `platform.architectures` says otherwise.
- **The old minor, during a minor upgrade.** Once a bump to 4.21 merges, the output has only `v4.21`, while clusters use the `v4.20` catalog until you [switch them](#changing-the-site-data). Keep the previous `v4.20` block until every cluster has moved.

Output for a hub whose layers enable nothing and spokes that enable `metallb`, with `architectures` added by hand:

```yaml
# imageset-config.yaml
kind: ImageSetConfiguration
apiVersion: mirror.openshift.io/v2alpha1
mirror:
  platform:
    channels:
      - name: stable-4.20
        minVersion: 4.20.8 # (1)!
        maxVersion: 4.20.12
    graph: true # (2)!
    architectures: [multi] # (3)!
  operators:
    - catalog: registry.redhat.io/redhat/redhat-operator-index:v4.20
      packages:
        - name: advanced-cluster-management # (4)!
          defaultChannel: release-2.17
          channels:
            - name: release-2.17
        - name: metallb-operator
          defaultChannel: stable
          channels:
            - name: stable
        - name: multicluster-engine # (5)!
          defaultChannel: stable-2.17
          channels:
            - name: stable-2.17
        - name: openshift-gitops-operator
          defaultChannel: latest
          channels:
            - name: latest
```

1.  The graph needs both ends of an upgrade. Before a bump merges, clusters still run the old release, so lower `minVersion` to the oldest release a cluster runs. A target outside the range isn't in your OSUS graph, so its bump waits at the guard.
2.  Mirrors the graph data and makes oc-mirror write `updateService.yaml`, whose two values go in `stack.updateService.config` ([Update Service](#update-service)).
3.  The payload your clusters run (`amd64` is the `x86_64` release). Clusters built with `hypershift` or `hive` run `multi`, `siteconfig` clusters `amd64`, imported ones whatever they were installed with. List both when you have both.
4.  With `openshift-gitops-operator`, from the hub's second render.
5.  Derived from `release-2.17`.

### PolicyStack releases

Your repository is created and updated from upstream's Git tags, mirrored in [Workstation](#workstation); there is no chart repository to mirror. CI runners install Helm and the validator with mise ([CI workflows](../reference/ci.md)): give them the same folder and variables on the same OS and architecture, or point mise at your mirrors with `url_replacements` ([Workstation](#workstation)). The validator's CRDs are committed in `tools/validator/crds/`, so it needs nothing else from the internet ([CRD schemas](../develop/validation.md#crd-schemas)).

### Git and the hub's Argo CD

Argo CD reads your repository before any Policy exists, and PolicyStack never manages the hub's Argo CD instance ([Hub file](../reference/fleet.md#hub-file)), so `trustedCA` below never reaches it. If your Git server uses a private CA, add it to Argo CD by hand as a [repository TLS certificate](https://argo-cd.readthedocs.io/en/stable/user-guide/private-repositories/).

## Site layer

Every cluster at the site lists the site layer:

```yaml
# fleet/prod-west-1.yaml
revision: main
valueFiles:
  - environments/prod.yaml
  - datacenters/dc2.yaml
```

Build `clusterResources` from oc-mirror's output, under the directory you passed as `--workspace` or `file://`, one list item per object:

```sh
cd <dir>/working-dir/cluster-resources
yq ea -p yaml -o yaml -P '[.] | map(del(.status)) | {"clusterResources": .}' \
  $(ls | grep -v -e updateService -e signature-configmap) # (1)!
```

1.  Leaves out the UpdateService, which needs the OSUS operator and is created by the `update-service` element ([Update Service](#update-service)), and the signature ConfigMap (`.json` and `.yaml`), which goes in `releaseSignatures` ([Release signatures](#release-signatures)).

Paste the output, indented, as `stack.disconnected.config.clusterResources`:

```yaml
# values/datacenters/dc2.yaml
global:
  catalogSources:
    redhat-operators: cs-redhat-operator-index-v4-20 # (1)!

stack:
  disconnected:
    enabled: true # (2)!
    config:
      clusterResources: # (3)!
        - apiVersion: config.openshift.io/v1
          kind: ImageDigestMirrorSet
          metadata:
            name: idms-operator-0
          spec:
            imageDigestMirrors:
              - mirrors: [mirror.dc2.example.com:8443/redhat]
                source: registry.redhat.io/redhat
        - apiVersion: operators.coreos.com/v1alpha1
          kind: CatalogSource
          metadata:
            name: cs-redhat-operator-index-v4-20
            namespace: openshift-marketplace
          spec:
            image: mirror.dc2.example.com:8443/redhat/redhat-operator-index:v4.20
            sourceType: grpc
      registryCAs:
        mirror.dc2.example.com..8443: | # (4)!
          -----BEGIN CERTIFICATE-----
          ...
      trustedCA: | # (5)!
        -----BEGIN CERTIFICATE-----
        ...
  remediations:
    config:
      allowedRegistries: # (6)!
        - mirror.dc2.example.com:8443
        - quay.io
        - registry.redhat.io
        - image-registry.openshift-image-registry.svc:5000
      allowedRegistriesForImport:
        - domainName: mirror.dc2.example.com:8443
          insecure: false
        - domainName: quay.io
          insecure: false
        - domainName: registry.redhat.io
          insecure: false
  upgrade:
    config:
      upstream: https://osus.dc2.example.com/api/upgrades_info/v1/graph # (7)!
```

1.  oc-mirror names the mirrored catalog `cs-<index>-<tag>`. This map renames the source in every OperatorPolicy the elements render and in the hub's bootstrap Subscriptions. Every shipped element names `redhat-operators`, except `nvidia-gpu` (`certified-operators`): add one key per catalog you mirror.
2.  `global` applies to every cluster listing this layer, element on or not. Enabling the element in the same file keeps the mapping and its CatalogSource together; a cluster with the mapping but not the catalog installs and upgrades no operator. [POLICY038](../reference/rules.md#rules) checks only that a source is a known name.
3.  Applied as is, with `musthave`: listed fields are set, nothing else on the object is touched ([ConfigurationPolicy](../concepts/acm.md#configurationpolicy)).
4.  The mirror registry's CA, keyed by host. A ConfigMap key can't contain `:`, so OpenShift reads `..` as the port separator.
5.  CAs of your other internal HTTPS servers: Git, Helm, OSUS, the RHCOS image server.
6.  Where the `remediations` element is enabled, its allowlist blocks every registry not on it, the mirror included. Keep the source registries: pods still reference images by source name and the mirror sets redirect the pull. Lists replace across layers ([Merge rules](../concepts/values.md#merge-rules)), so restate the element's defaults. The element only adds: revoking a registry is manual ([remediations README](https://github.com/PolicyStack/PolicyStack/blob/main/stack/remediations/README.md#settings)).
7.  Your OSUS graph URL. The `upgrade` element ships enabled, so this repoints every standalone cluster listing the layer, the hub included, at once ([Update service](upgrades.md#update-service)).

!!! info "registryCAs or trustedCA"
    `registryCAs` becomes ConfigMap `openshift-config/registry-cas`, referenced by the image config's `additionalTrustedCA`: trusted for image pulls, builds and imports. `trustedCA` joins the cluster-wide trust bundle through the Proxy, which the CVO, operators and every ConfigMap labelled `config.openshift.io/inject-trusted-cabundle` use. Mirror registry CA in `registryCAs`, every other internal CA in `trustedCA`, a server used both ways in both. The CVO trusts only the trust bundle, so an OSUS CA in `registryCAs` alone leaves `RetrievedUpdates=False`.

!!! warning "Before you enable the element"
    - **Existing image config CA.** An `additionalTrustedCA` naming another ConfigMap is repointed at `registry-cas`, and its registries stop being trusted. Copy its keys into `registryCAs` first: `oc get image.config cluster -o jsonpath={.spec.additionalTrustedCA.name}`.
    - **Existing Proxy trustedCA.** A Proxy pointing at a ConfigMap other than `user-ca-bundle` is repointed, and its CAs leave the bundle. Copy them into `trustedCA` first.
    - **Default catalogs disappear.** The `operatorhub` policy sets `disableAllDefaultSources: true`. Any Subscription `global.catalogSources` doesn't rename, including hand-made ones, stops resolving. Add the mapping and the mirrored CatalogSource in the commit that enables the element.

### Release signatures

Before an upgrade the CVO checks the release image's signature; a disconnected cluster reads it from ConfigMap `openshift-config-managed/mirrored-release-signatures`, or the upgrade stops with `ReleaseAccepted=False`. `config.releaseSignatures` becomes that ConfigMap's `binaryData`, keyed as oc-mirror writes them (`sha256-<release digest>-<n>`, one base64 signature each). Merge each oc-mirror run's signatures into the site layer:

```sh
yq -i '.stack.disconnected.config.releaseSignatures *= (load("<dir>/working-dir/cluster-resources/signature-configmap.json").binaryData | ... style="")' \
  values/datacenters/dc2.yaml # (1)!
```

1.  `*=` keeps earlier runs' keys, so the layer holds every release a cluster may still upgrade to. `style=""` writes block YAML. `yq -i` also drops blank lines and normalizes comments, so review the diff, or keep `releaseSignatures` in a file of its own.

```yaml
# values/datacenters/dc2.yaml, after the command
stack:
  disconnected:
    config:
      releaseSignatures:
        sha256-3c8e...b1f2-1: owGbwMvMwMEoOU9... # (1)!
```

1.  Shortened. A key that doesn't match `sha256-<64 hex>-<n>`, or a value that isn't base64, fails the render.

The `signatures` policy owns the ConfigMap's `binaryData` with `mustonlyhave`: delete a key and the signature leaves every cluster. Its other labels and annotations are untouched. Empty `releaseSignatures`, the default, renders no policy. If `clusterResources` still holds `mirrored-release-signatures`, the render fails (two templates would own one ConfigMap): move its `binaryData` here and drop it from `clusterResources` in one commit. To hold upgrades until the signature arrives, turn on the [signature check](upgrades.md#release-signature-check) in this layer.

### Check it

On the hub, `oc get policies.policy.open-cluster-management.io -n <cluster>` lists `resources`, `registry-ca`, `trusted-ca`, `operatorhub` and, with signatures, `signatures`, as `pstack.<policy>-disconnected-<cluster>`, all Compliant. A NonCompliant one names the object at fault. On the cluster:

```sh
oc get imagedigestmirrorsets,catalogsources -A
oc get packagemanifests -n openshift-marketplace -l catalog=cs-redhat-operator-index-v4-20 # the mirrored packages
oc get mcp # nodes take new mirror sets through a pool update; wait for UPDATED True
```

## The hub

The bootstrap installs ACM and GitOps from the mirrored catalog, so the hub needs it before PolicyStack exists.

1.  Install the hub disconnected, following Red Hat's docs, with the mirror registry's CA in the install-config `additionalTrustBundle`. The steps below apply no CA.
2.  Apply oc-mirror's output by hand, except the UpdateService:

    ```sh
    cd working-dir/cluster-resources
    for f in $(ls | grep -v updateService); do oc apply -f "$f"; done
    ```

3.  [Install the operators](../start/install.md#install-the-operators) with `-f values/datacenters/dc2.yaml` before the hub's own layer, so `global.catalogSources` points the Subscriptions at the mirror.
4.  [Install PolicyStack](../start/install.md#install-policystack) with `--set-string gitRepo=<your internal Git URL>`, once Argo CD can [reach Git](#git-and-the-hubs-argo-cd).
5.  List the site layer in `fleet/hubs/<hubName>.yaml`, with the `version` or `channel` you mirrored for. The `disconnected` element then adopts the objects you applied by name, and changes any that differ from `clusterResources`.

    ```yaml
    # fleet/hubs/acm-dc2.yaml
    revision: main
    channel: stable-4.20
    valueFiles:
      - datacenters/dc2.yaml
      - topologies/single-node.yaml
    ```

## What the element applies

Every policy is on; turn one off with `policies.<policy>.enabled: false`.

| Policy | Applies | With empty input |
|---|---|---|
| `resources` | `config.clusterResources`, as is. | Checks nothing, which [POLICY082](../reference/rules.md) fails. |
| `registry-ca` | ConfigMap `openshift-config/registry-cas` and `additionalTrustedCA` on `image.config.openshift.io/cluster`. With `update-service` enabled, also key `updateservice-registry` ([Registry CA](#registry-ca)). | Only its `stale` check (below). |
| `trusted-ca` | ConfigMap `openshift-config/trusted-cas` = `user-ca-bundle` (the installer's `additionalTrustBundle`, read by an ACM template on every check and never written) + `config.trustedCA`, with the Proxy's `trustedCA` pointing at it. Lands in every injected trust bundle, including the repo server of an Argo CD instance the `gitops` element manages. | Only its `stale` check. |
| `signatures` | ConfigMap `openshift-config-managed/mirrored-release-signatures` ([Release signatures](#release-signatures)). | Not rendered. |
| `operatorhub` | `OperatorHub` `disableAllDefaultSources: true`. | |

The `stale` checks are InformOnly: NonCompliant while `registry-cas` or `trusted-cas`, left from an earlier value and still trusted, exists ([Changing the site data](#changing-the-site-data)). Turning the policy off removes its `stale` check too.

## Changing the site data

No template sets `pruneObjectBehavior` ([Removal and pruning](../concepts/removal.md)), so an object dropped from `clusterResources`, a policy turned off, or the element disabled stays on the cluster: an old CatalogSource keeps its pod, the OperatorHub stays disabled. The CA and signature ConfigMaps are `mustonlyhave`, so a removed key disappears, but emptying `registryCAs`, `trustedCA` or `releaseSignatures` leaves the last ConfigMap, and for the CAs the reference to it. Clean up by hand:

```sh
# registry-cas
oc patch image.config.openshift.io cluster --type=json -p '[{"op":"remove","path":"/spec/additionalTrustedCA"}]'
oc delete configmap registry-cas -n openshift-config
# trusted-cas ("name":"" if user-ca-bundle doesn't exist)
oc patch proxy/cluster --type merge -p '{"spec":{"trustedCA":{"name":"user-ca-bundle"}}}'
oc delete configmap trusted-cas -n openshift-config
```

- **A new oc-mirror run.** Regenerate and replace `clusterResources` whole: oc-mirror v2's mirror sets cover the whole image set every run, and a list in a later layer replaces, not adds.
- **Old signatures.** Each run's `signature-configmap.json` holds only its releases; the [yq command](#release-signatures) keeps earlier ones. Delete a release's keys once no cluster will upgrade to it.
- **A new catalog version** (`v4-20` to `v4-21`, when clusters move minor):
    1.  Mirror the new index and add its CatalogSource to `clusterResources`, next to the old one.
    2.  Once a cluster finishes its upgrade to 4.21, set `global.catalogSources.redhat-operators: cs-redhat-operator-index-v4-21` in `values/clusters/<cluster>.yaml` (the new index may hold bundles that need 4.21). Maps merge, so this key overrides the site's.
    3.  Once every cluster has moved, change the site mapping, drop the overrides and the old CatalogSource, then `oc delete catalogsource cs-redhat-operator-index-v4-20 -n openshift-marketplace` on each cluster.

## Update Service

A disconnected cluster gets no upgrade graph unless `stack.upgrade.config.upstream` points at your OSUS, so every `version` bump waits forever at the [guard](upgrades.md#the-upgrade-element). Hosted clusters take it from the HostedCluster instead ([Hosted clusters](#hosted-clusters)).

### Run OSUS

The [`update-service`](https://github.com/PolicyStack/PolicyStack/tree/main/stack/update-service) element follows Red Hat's [disconnected update procedure](https://docs.redhat.com/en/documentation/openshift_container_platform/latest/html/disconnected_environments/updating-a-cluster-in-a-disconnected-environment): it installs the OpenShift Update Service Operator (`cincinnati-operator`, channel `v1`) and creates UpdateService `update-service` with 2 replicas from the two values in oc-mirror's `updateService.yaml`. Enable it on one cluster, usually the hub; one instance serves a whole site. Run a second, on another cluster, only when an environment must get different update recommendations.

```yaml
# values/clusters/<hubName>.yaml
stack:
  updateService:
    enabled: true
    config:
      releases: mirror.dc2.example.com:8443/openshift/release-images # (1)!
      graphDataImage: mirror.dc2.example.com:8443/openshift/graph-image:latest # (2)!
```

1.  `spec.releases`: the repository of mirrored release images, with no tag or digest. A tag, a digest or an empty value fails the render. Red Hat requires a repository of their own, or OSUS uses excessive memory.
2.  `spec.graphDataImage`. oc-mirror pushes a new one every run, and the operator re-resolves the tag every 5 minutes, so a new graph needs no values change.

`ready-update-service-<cluster>` is NonCompliant until UpdateService `ReconcileCompleted` is True, Deployment `update-service` is Available and Route `update-service-route` is admitted: the operator sets `ReconcileCompleted` even when the Route failed. The namespace gets `openshift.io/node-selector: ""`, so a cluster default node selector doesn't restrict the pods.

#### Registry CA

The operator reads the release registry's CA only from key `updateservice-registry` of the ConfigMap the image config's `additionalTrustedCA` names, which is `registry-cas` with the `disconnected` element on. While `update-service` is enabled, `disconnected` copies the `registryCAs` entry for the `releases` host into that key, and removes it when you disable `update-service`.

!!! warning
    Enable `disconnected` on the same cluster, with the `releases` host in `registryCAs` as `host..port` and the full chain to the root CA. Otherwise UpdateService `RegistryCACertFound` is False and, for a private CA, the graph builder can't read the release images.

### Point clusters at it

Once `ready-update-service-<hubName>` is Compliant, read the graph URL on that cluster:

```sh
oc get updateservice update-service -n openshift-update-service \
  -o jsonpath='{.status.policyEngineURI}/api/upgrades_info/v1/graph{"\n"}'
curl -sk --header Accept:application/json '<url>?channel=stable-4.20' | jq '.nodes | length' # (1)!
```

1.  Releases OSUS offers in that channel. 0 means none of the mirrored releases are in it.

Set the URL as `stack.upgrade.config.upstream` in the site layer and as `install.hostedCluster.spec.updateService` for [hosted clusters](#hosted-clusters). The Route serves the OSUS cluster's default ingress certificate: every standalone cluster whose CVO doesn't trust it, the OSUS cluster included, needs its CA in `trustedCA`.

??? failure "`availableUpdates` empty or missing the target"
    OSUS only offers mirrored releases:

    - The target is outside the mirrored `minVersion`/`maxVersion`.
    - oc-mirror didn't mirror the cluster's payload architecture ([What to mirror](#what-to-mirror)).
    - The CVO can't reach or trust OSUS: `oc get clusterversion version -o jsonpath='{.status.conditions[?(@.type=="RetrievedUpdates")]}'` says why.

??? info "Removing OSUS"
    No template prunes, so disabling the element leaves the operator and UpdateService running. Repoint `upstream` first, run `oc delete updateservice update-service -n openshift-update-service` (Red Hat deletes it before the operator), then follow [Stopping and uninstalling](operators.md#stopping-and-uninstalling).

## Clusters the hub builds

For every engine, the hub Secret named by `install.credential` ([Install keys](../reference/lifecycle.md#install-keys)) needs the mirror registry's auth in its `pullSecret`. Every engine pulls the release image by tag, `<install.releaseRepository>:<version>-<arch>`, which an ImageDigestMirrorSet doesn't redirect, so point `releaseRepository` at oc-mirror's release repository:

```yaml
# values/datacenters/dc2.yaml
install:
  releaseRepository: mirror.dc2.example.com:8443/openshift/release-images
```

Only a built cluster's `lifecycle-<cluster>` Application reads `install`, so imported clusters ignore it. Set it before the hub builds a cluster: on a running `hypershift` cluster a new value changes the release image, which rolls the control plane and replaces or updates every node. Each engine also needs mirrors and the mirror CA for the install itself, below.

### Hosted clusters

HyperShift writes a hosted cluster's image config, Proxy, node mirrors and, with the default `olmCatalogPlacement: management`, its OperatorHub from the HostedCluster, so policies writing them in the guest would fight it. Set them through `install.hostedCluster`; on the guest, `disconnected` keeps only the CatalogSource. For the same reason, turn off the `remediations` element's `registries` policy on guests and set the allowlist in `install.hostedCluster.spec.configuration.image` (`registrySources`, `allowedRegistriesForImport`).

```yaml
# values/datacenters/dc2.yaml
install:
  releaseRepository: mirror.dc2.example.com:8443/openshift/release-images
  hostedCluster:
    spec:
      imageContentSources: # (1)!
        - source: quay.io/openshift-release-dev/ocp-release
          mirrors: [mirror.dc2.example.com:8443/openshift/release-images]
        - source: quay.io/openshift-release-dev/ocp-v4.0-art-dev
          mirrors: [mirror.dc2.example.com:8443/openshift/release]
        - source: registry.redhat.io/redhat
          mirrors: [mirror.dc2.example.com:8443/redhat]
        # ...one entry per imageDigestMirrors item in oc-mirror's idms-oc-mirror.yaml
      configuration:
        operatorhub:
          disableAllDefaultSources: true # (2)!
      updateService: https://osus.dc2.example.com/api/upgrades_info/v1/graph # (3)!
```

1.  Every entry of oc-mirror's ImageDigestMirrorSets, same shape. Without `ocp-v4.0-art-dev` the install fails pulling payload images.
2.  Replaces the guest's `operatorhub` policy, turned off below.
3.  The hosted CVO runs on the hub, so use a URL the hub reaches. Without it, a `version` bump with `channel` set holds forever. `hive` and `siteconfig` clusters ignore `install.hostedCluster`.

```yaml
# values/clusters/hcp-agent.yaml
install:
  hostedCluster:
    spec:
      additionalTrustBundle:
        name: hcp-agent-mirror-ca # (1)!
  manifests: # (2)!
    - apiVersion: v1
      kind: ConfigMap
      metadata:
        name: hcp-agent-mirror-ca
        namespace: clusters # (3)!
      data:
        ca-bundle.crt: |
          -----BEGIN CERTIFICATE-----
          ...
stack:
  disconnected:
    policies:
      registry-ca:
        enabled: false
      trusted-ca:
        enabled: false
      operatorhub:
        enabled: false
      signatures: # (4)!
        enabled: false
    config:
      clusterResources: # (5)!
        - apiVersion: operators.coreos.com/v1alpha1
          kind: CatalogSource
          metadata:
            name: cs-redhat-operator-index-v4-20
            namespace: openshift-marketplace
          spec:
            image: mirror.dc2.example.com:8443/redhat/redhat-operator-index:v4.20
            sourceType: grpc
```

1.  A hub ConfigMap with key `ca-bundle.crt` in the HostedCluster's namespace. Name it per cluster: `install.manifests` are deleted with their cluster, so a shared one disappears with the first.
2.  Hub objects created before the cluster ([Install keys](../reference/lifecycle.md#install-keys)). A list, so it replaces `manifests` from other layers, and the fleet file's `install` overrides this file's: keep a cluster's manifests in one place.
3.  `install.namespace`, `clusters` by default.
4.  `releaseSignatures` is a map, so the guest inherits the site's; HyperShift upgrades the guest from the HostedCluster.
5.  Replaces the site's list with CatalogSources only, restated in full; otherwise the guest inherits the site's mirror sets.

### Hive clusters

The installer takes mirrors and the mirror CA from the install-config, into which `install.hive.installConfig` is merged as is:

```yaml
# values/platforms/vmware.yaml, or the cluster's own file
install:
  hive:
    installConfig:
      imageDigestSources: # (1)!
        - source: quay.io/openshift-release-dev/ocp-release
          mirrors: [mirror.dc2.example.com:8443/openshift/release-images]
        - source: quay.io/openshift-release-dev/ocp-v4.0-art-dev
          mirrors: [mirror.dc2.example.com:8443/openshift/release]
        # ...one entry per imageDigestMirrors item in oc-mirror's idms-oc-mirror.yaml
      additionalTrustBundle: |
        -----BEGIN CERTIFICATE-----
        ...
```

1.  Every entry of oc-mirror's ImageDigestMirrorSets, same shape. Without `ocp-v4.0-art-dev` the install fails pulling payload images. Once built and imported, the cluster's mirror sets are managed by `disconnected` like any other's.

!!! warning
    Keep `install.hive` out of layers other engines read. The lifecycle schema rejects it on a `hypershift` or `siteconfig` cluster: `lifecycle-<cluster>` shows `install.hive: Must have at most 0 properties`.

### Bare metal

`siteconfig` clusters install through the hub's assisted service, which builds the discovery ISO each host boots ([Pick an engine](../concepts/lifecycle.md#pick-an-engine)), so the hub holds their mirrors. The [`cim`](https://github.com/PolicyStack/PolicyStack/tree/main/stack/cim) element, which configures AgentServiceConfig `agent`, reads the `disconnected` config from the hub's own layers, enabled there or not:

| From | To |
|---|---|
| ImageDigestMirrorSets in `clusterResources` (ImageTagMirrorSets are ignored: the installer pulls by digest) | `registries.conf` in ConfigMap `multicluster-engine/assisted-mirror`, the AgentServiceConfig `mirrorRegistryRef` |
| `registryCAs` | `ca-bundle.crt` in the same ConfigMap |
| `trustedCA`, only when `osImages` is set, for downloading your ISOs over HTTPS | ConfigMap `image-service-additional-ca`, the `OSImageCACertRef` |

Assisted writes them into the discovery ISO and each spoke's install-config, so the spoke installs from the mirror with its ImageDigestMirrorSet in place.

```yaml
# values/clusters/<hubName>.yaml
stack:
  cim:
    enabled: true
    config:
      osImages: # (1)!
        "4.20":
          version: 9.6.20251015-1 # (2)!
          url: https://images.dc2.example.com/rhcos-4.20-x86_64-live.iso
```

1.  Replaces the default list, which points at mirror.openshift.com. List every version the hub's `siteconfig` clusters install, and host the ISOs yourself.
2.  RHCOS version of the ISO.

!!! note "Limits of hub-side mirrors"
    - One mirror set per hub: every `siteconfig` cluster it builds gets the hub's mirrors, even at another site.
    - `ibi` (image-based install) doesn't use the assisted service. Put an ImageDigestMirrorSet in a ConfigMap through `install.manifests` and list it in `siteconfig.extraManifests`.
    - The AgentServiceConfig is `musthave`, which never removes fields: remove a dropped `osImages` entry, or `mirrorRegistryRef` once no mirrors remain, with `oc edit agentserviceconfig agent`.
