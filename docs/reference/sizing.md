# Hub sizing

Argo CD settings for hubs with many clusters. PolicyStack doesn't manage the hub's Argo CD instance, `openshift-gitops` ([Enable the elements](../guides/operators.md#enable-the-elements)), so set these once by hand on its `ArgoCD` resource. They apply to the whole instance.

## What grows

ApplicationSet `policystack` creates one Application per element per cluster: 100 clusters with 15 elements is 1,500 Applications, plus one `lifecycle-<cluster>` per cluster the hub builds ([ApplicationSets](../concepts/architecture.md)). All of them render on the hub's one Argo CD instance. Count yours with `oc get applications.argoproj.io -n openshift-gitops --no-headers | wc -l`.

| Component | Work | Grows with |
|---|---|---|
| ApplicationSet controller | Every 3 minutes, renders every Application and writes a status listing each. | Applications |
| Application controller | Compares each Application with Git about every 3 minutes. Every 10 seconds, counts the Applications of every cluster secret. | Applications; clusters × Applications |
| Repo server | Runs `helm template` when no cached render matches: a commit to a file the render reads ([Render cache](../concepts/architecture.md#render-cache)), a Redis restart, or after 24 hours. | Applications on a changed revision |
| Server | Holds every Application in memory for the UI and CLI. | Applications |

## Every hub

Two settings cost nothing at small scale and remove the first two limits a growing hub hits:

| Setting | Component | Why |
|---|---|---|
| `ARGO_CD_UPDATE_CLUSTER_INFO_TIMEOUT=60s` | Application controller | Counting Applications per cluster secret looks up every Application's destination once per cluster, and PolicyStack reads none of the result. At 100 clusters with 15 elements this costs about one CPU core on GitOps 1.18 and 1.19 at the default 10 seconds; once a minute cuts it by 6. Takes a duration between `10s` and `1m`: `60` or `5m` silently falls back to `10s`. |
| `ARGOCD_APPLICATIONSET_CONTROLLER_MAX_RESOURCES_STATUS_COUNT=5000` | ApplicationSet controller | `policystack`'s status lists every Application, about 180 bytes each. At about 8,600 Applications it exceeds etcd's 1.5 MiB request limit, and the controller stops creating, updating and deleting Applications ([Stalled ApplicationSet](#stalled-applicationset)). The cap shortens only the list. |

A merge patch replaces each `env` list, so first print the existing ones and add their entries to the patch:

```sh
oc get argocd openshift-gitops -n openshift-gitops \
  -o jsonpath='{.spec.controller.env}{"\n"}{.spec.applicationSet.env}{"\n"}'

oc patch argocd openshift-gitops -n openshift-gitops --type merge -p '
spec:
  controller:
    env:
      - name: ARGO_CD_UPDATE_CLUSTER_INFO_TIMEOUT
        value: 60s
  applicationSet:
    env:
      - name: ARGOCD_APPLICATIONSET_CONTROLLER_MAX_RESOURCES_STATUS_COUNT
        value: "5000"
'
```

The operator restarts both controllers.

## By fleet size

Starting points from benchmarks of Argo CD's code, not from a live hub. Watch the metrics in the last column and adjust.

| Applications | Setting | Value | Watch |
|---|---|---|---|
| Over 750 (about 50 clusters) | OpenShift GitOps version | 1.20 or later: Argo CD 3.3 counts Applications per cluster 4 to 7 times faster than the 3.1 in GitOps 1.18 and 1.19 | Controller CPU |
| Over 1,500 | `spec.controller.appSync` and controller env `ARGOCD_RECONCILIATION_JITTER` | `600s` and `120s`; over 4,500 Applications, `900s` and `300s` | `argocd_app_reconcile`, `workqueue_depth` |
| Over 1,500 | `spec.repo.replicas`, `spec.repo.resources` | 2 replicas, 2Gi memory; over 4,500 Applications, 3 replicas with 2 CPU | `argocd_repo_pending_request_total`, repo-server OOMKilled |
| Over 3,000 | `spec.server.resources` memory limit | `512Mi`; over 7,500 Applications, `1Gi` | argocd-server OOMKilled |
| Over 4,500 | Controller env `ARGOCD_ENABLE_K8S_EVENT` | `OperationCompleted,StatusRefreshed` | Event creates by the controller |

What each costs:

- **`appSync`**: how often each Application is compared with Git when nothing pushes a change. Each comparison writes status, so at 7,500 Applications the default 3 minutes is about 40 writes a second, close to the controller's API rate limit. A longer interval delays a commit to a branch-pinned `revision` by up to that long, unless a [webhook](#webhooks) reports pushes. The operator overrides `ARGOCD_RECONCILIATION_TIMEOUT` in `env`, so use `appSync`. Never `0s`, which turns comparison off.
- **Jitter** spreads the comparisons over that many seconds instead of starting them together.
- **Repo server replicas** matter only for bursts. A commit to `lib/` or the root `values.yaml` re-renders every Application at that revision, about 0.15 CPU seconds each: 7,500 take about 20 minutes on one core. Leave `ARGOCD_REPO_SERVER_PARALLELISM_LIMIT` unset.
- **`ARGOCD_ENABLE_K8S_EVENT`** limits the Kubernetes Events the controller creates, about four per sync by default, through the same API rate limit as status writes. Keeps sync results and deletion errors; drops sync-started and transition events from the UI's Events tab.

## Webhooks

Without webhooks a push reaches Argo CD within about 6 minutes ([Fleet files](../concepts/overview.md#fleet-files)):

- **Argo CD webhook** (`/api/webhook` on the `openshift-gitops-server` Route): refreshes only the Applications whose source matches the push. Cheap at any size, and offsets a longer `appSync`.
- **ApplicationSet webhook**: re-runs the ApplicationSets with Git caching off, about two uncached revision lookups per cluster per push. Above about 100 clusters, or with a rate-limited Git server, prefer the Argo CD webhook and let fleet changes wait for the 3-minute cycle.

## Only PolicyStack on the instance

Argo CD caches every resource type on the hub to track what its Applications own, and an ACM hub has hundreds of types and many objects per cluster. If the instance runs only PolicyStack, restrict it to the kinds PolicyStack renders:

```sh
oc patch argocd openshift-gitops -n openshift-gitops --type merge -p '
spec:
  resourceInclusions: |
    - apiGroups: [policy.open-cluster-management.io]
      kinds: [Policy, PolicySet, PlacementBinding]
    - apiGroups: [cluster.open-cluster-management.io]
      kinds: [Placement]
'
```

!!! danger "Every other Application loses the excluded kinds"
    Argo CD skips excluded kinds without an error: another Application on this instance that renders a Deployment never applies it. Leave out `clusters` in each entry too: Argo CD matches it against the in-cluster API server's internal address, so `https://kubernetes.default.svc` matches nothing.

## Stalled ApplicationSet

New fleet files and elements get no Applications and deleted ones keep theirs, while the ApplicationSet shows no `ErrorOccurred` condition: its status exceeds etcd's request size. Confirm, then set the status cap ([Every hub](#every-hub)):

```sh
oc logs -n openshift-gitops deploy/openshift-gitops-applicationset-controller | grep 'request is too large'
```

## Not worth changing

- **Controller sharding.** Argo CD shards by destination cluster, and every PolicyStack Application targets the hub, so all stay on one shard.
- **Status and operation processors, client QPS.** Below about 9,500 Applications the controller is CPU-bound before it runs out of workers or API rate.
- **`ignoreResourceUpdates` for status.** Argo CD 3.x already ignores status-only updates.
- **`orphanedResources` on the `default` project.** Every change to an unmanaged object in `open-cluster-management`, where ACM's pods, leases and ConfigMaps live, would refresh every PolicyStack Application.
