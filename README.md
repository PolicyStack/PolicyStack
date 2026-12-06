# PolicyStack
PolicyStack configures OpenShift clusters from Git through ACM governance policies. Each directory under `stack/` is an element: a Helm chart that renders ACM `Policy` objects for one product through the [policy-library](lib/policy-library) chart. On the ACM hub, an Argo CD ApplicationSet creates one Application per element for every managed cluster with a fleet file, at the revision that file pins; ACM then enforces the Policies on each cluster and reports compliance on the hub.

Create your own repository from a release with the launcher (needs git 2.43 or later, make, [mise](https://mise.jdx.dev) and `oc`; [Your workstation](https://policystk.io/start/install/#your-workstation)):

<!-- x-release-please-start-version -->

```sh
mise x uv@0.13 -- uvx --python 3.14 \
  --from 'git+https://github.com/PolicyStack/PolicyStack.git@v2.1.0#subdirectory=tools/policystack' \
  policystack install ~/my-fleet
```

<!-- x-release-please-end -->

- Documentation: https://policystk.io/ (source in [`docs/`](docs/))
- Installation: https://policystk.io/start/install/
- Element settings: `stack/<element>/README.md`
