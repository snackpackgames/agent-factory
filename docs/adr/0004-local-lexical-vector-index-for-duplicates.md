---
status: accepted
---

# Local Lexical Vector Index for Duplicate Protection

Duplicate protection embeds each declaration as sparse hashed vectors (normalized token trigrams plus identifier subwords, weighted by inverse document frequency) and compares them by cosine similarity, using only the Go standard library.

## Considered Options

- **Neural embeddings through an API:** Rejected because it sends adopters' source code to a third party, needs a secret in PR jobs that deliberately run without secrets, and makes a merge gate depend on a remote model's version.
- **A bundled model or vector database (ONNX, sqlite-vec, LanceDB):** Rejected because it breaks the zero-dependency rule and `action.yml` compiles the CLI on every adopter run.
- **Exact token-clone detection:** Rejected because renaming identifiers defeats it and it cannot answer "does this already exist?".

## Consequences

- Checks are offline, deterministic, and fast enough to rebuild from scratch, so `check-pr` never trusts a cache from the PR.
- A learned embedding model would match functions by what they do. This index matches names and structure, so independent rewrites are usually missed. `agent-factory search` and review cover part of that gap.
- Declarations are found with regular expressions, so unusual syntax may be split coarsely or missed.
- Changing chunking or embedding requires bumping `cacheVersion` and rechecking the default threshold. On this repository, 0.85 flags near-identical client methods and leaves parallel formatters (0.74) alone.
