# PolicyStack

PolicyStack configures OpenShift clusters from Git through Red Hat Advanced Cluster Management (ACM) governance policies. It is for admins who run an ACM hub and want every cluster's operators and settings reviewed in Git, rolled out cluster by cluster, and reported as compliant or not. It adds no controller of its own: one ApplicationSet points the hub's OpenShift GitOps (Argo CD) at your repository, and ACM does the rest.

You create your own repository from a PolicyStack release, describe each cluster in it, and turn on the elements you want. An element is a Helm chart under `stack/` that configures one product, such as cert-manager, MetalLB or the Compliance Operator.

## How it works

A commit reaches a cluster through its fleet file, the hub's Argo CD and ACM: [How a change reaches a cluster](concepts/overview.md#how-a-change-reaches-a-cluster). The objects the install creates, including the `policystack-lifecycle` ApplicationSet that builds clusters: [Objects](reference/install.md#objects).

## Why it works this way

- A commit reaches a cluster only through that cluster's own revision and values, so you promote a change cluster by cluster and roll back by moving the pin back ([Rolling out changes](guides/rollout.md)).
- A Policy can enforce its state or only report drift, and every cluster's compliance is visible on the hub. One values key turns a set of clusters report-only for a dry run ([Dry run](guides/rollout.md#dry-run)).
- Argo CD writes only to the hub. Each cluster's governance add-on pulls its own Policies, the way ACM delivers every policy.

## Where to start

1. [Installation](start/install.md): create your repository and set up a hub.
2. [First cluster](start/first-cluster.md): onboard a cluster and turn on an element.
3. [How PolicyStack works](concepts/overview.md): the full model and the terms the rest of the docs use.

| Section | Read it when |
|---|---|
| [Concepts](concepts/overview.md) | You want to know how the parts fit and why |
| [Guides](guides/rollout.md) | You run a hub: rollouts, operator versions, building clusters, upgrades |
| Elements | You configure an element. Its settings are in [`stack/<element>/README.md`](https://github.com/PolicyStack/PolicyStack/tree/main/stack); elements that need decisions have a guide in the Elements section |
| [Develop](develop/elements.md) | You write or change an element |
| [Reference](reference/fleet.md) | You look up a key, label, rule or workflow |
| [Contributing](contributing.md) | You change the framework itself |
