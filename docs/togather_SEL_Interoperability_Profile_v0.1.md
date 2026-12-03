# SEL Interoperability Profile v0.1 — DEPRECATED

**Status:** Deprecated 2026-12-02. Superseded by
[Core Profile v0.2](./interop/core-profile-v0.2.md).  
**Why this file still exists:** inbound links, and citations to "SEL §4.3" or
"SEL §5" written against this file. It carries no content of its own and MUST NOT
be edited.

---

## Read this instead

**[SEL Core Interoperability Profile v0.2](./interop/core-profile-v0.2.md)** is the
single canonical profile. It contains everything this file contained, plus §4 (export
formats and change feed semantics) and §5 (reconciliation requirements), which were
missing from the other v0.1 copy.

## Where things went

This file was one of two documents both labelled v0.1. Neither was a superset of the
other, and they disagreed on section numbers. The mapping is:

| You want | Read |
| :--- | :--- |
| URI scheme, identifier rules | Core Profile v0.2 §1 |
| Canonical JSON-LD output | Core Profile v0.2 §2 |
| Flexible input acceptance | Core Profile v0.2 §2.5 |
| Required fields, SHACL validation | Core Profile v0.2 §3 |
| Export formats | Core Profile v0.2 §4.1 |
| Bulk dataset export | Core Profile v0.2 §4.2 |
| Change feed semantics (was §4.3 here) | Core Profile v0.2 §4.3, and the wire contract in [API Contract v1 §5](./interop/api-contract-v1.md#5-change-feed) |
| Federation sync (was §4.4 here) | Core Profile v0.2 §4.4, and [Federation Protocol v1](./interop/federation-v1.md) |
| Reconciliation (was §5 here) | Core Profile v0.2 §5, and [API Contract v1 §6](./interop/api-contract-v1.md#6-reconciliation-contracts) |
| Provenance model | Core Profile v0.2 §6 |
| License policy | Core Profile v0.2 §7 |
| Test suite and conformance | Core Profile v0.2 §8 |
| Glossary, version history | Core Profile v0.2 §9 |

## For implementers who cited this file

If you implemented against this file's §4.3 (Change Feed) or §5 (Reconciliation), the
requirements moved but did not change. What did change is the wire-level detail, which
never matched the implementation and is now corrected in
[API Contract v1 §5](./interop/api-contract-v1.md#5-change-feed). Read that section
before trusting any field name from an older copy.

---

**Last Updated:** 2026-12-02
