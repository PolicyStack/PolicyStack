# PolicyStack Tools

| Path | What it does | Docs |
|---|---|---|
| `create-element.sh <name> "<description>"` | Copies `sample-element/` to `stack/<name>/` and generates its README | [Workflow](https://policystk.io/develop/elements/#workflow) |
| `sample-element/` | The element `create-element.sh` copies | [Sample element](https://policystk.io/develop/elements/#sample-element) |
| `doc-generator.py` | Writes `stack/<element>/README.md` from `Chart.yaml`, `values.yaml` and `converters/`. Run with `uv run` | [Element reference](https://policystk.io/develop/elements/#element-reference) |
| `validator/` | Renders every element per fleet file and checks the rules. Run through `mise run validate`, `preview` and `test` | [Validation](https://policystk.io/develop/validation/), [Validator rules](https://policystk.io/reference/rules/) |
| `policystack/` | The launcher: `mise run ps` and `mise run update` | [Launcher](https://policystk.io/reference/launcher/) |

Upstream only; copier leaves them out of adopter repositories: `test_doc_generator.py`,
`requirements-docs.txt`, `policystack/tests/`, and the validator's Go source, tests and test data,
which copies replace with the release binary `mise.toml` pins ([Contributing](https://policystk.io/contributing/)).
