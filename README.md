# PolicyStack
PolicyStack manages OpenShift cluster configuration as ACM policies. Each directory under `stack/` is an element: a Helm chart that renders `Policy` objects through the [policy-library](https://github.com/PolicyStack/PolicyStack/tree/main/lib/policy-library) chart in `lib/`. On the ACM hub, an Argo CD ApplicationSet creates one Application per element for every managed cluster with a fleet file in Git, at the revision that file pins. Argo CD syncs the policies to the hub and ACM enforces them on each cluster.

Documentation: https://policystk.io/ (source in [`docs/`](docs/)). Each element's settings are listed in `stack/<element>/README.md`.
The diagram in [How it works](docs/index.md#how-it-works) shows how a commit reaches a cluster.

## Quick start

You need git 2.43 or later, make, [mise](https://mise.jdx.dev) and `oc` ([Your workstation](https://policystk.io/start/install/#your-workstation)). Create your own repository from a release with the launcher, which asks for the release and the elements:

<!-- x-release-please-start-version -->

```sh
mise x uv@0.13 -- uvx --python 3.14 \
  --from 'git+https://github.com/PolicyStack/PolicyStack.git@v2.0.1#subdirectory=tools/policystack' \
  policystack install ~/my-fleet
```

<!-- x-release-please-end -->

Then push it and install PolicyStack on the hub: [Installation](https://policystk.io/start/install/).
