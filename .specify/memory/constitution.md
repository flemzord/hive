# Hive Constitution

**Proposed amendment 2.0.0, December 13, 2026.** Pending review.
Version 1.0.0 remains in effect until approval and merge.
See the [decision to rebuild the project](../../docs/adr/0001-hive.md).

## Core Principles

### I. Simplicity first

Every change MUST use the smallest design that meets the verified need.
Runtime dependencies MUST stay to a minimum. The system MUST be easy to
operate, diagnose, and restore. The implementation plan MUST identify and
justify added complexity, including every new component, service, or runtime
dependency. Unjustified complexity blocks delivery.

### II. Usable by agents and visible to people

Every feature MUST have a programmatic interface that agents can use.
That interface MUST produce stable, documented, machine-readable output.
People MUST be able to inspect actions, results, and state available to
agents. The system MUST NOT keep operational state that only agents can
access. This allows automation while preserving human oversight.

### III. Secure by default

The system MUST NOT use shared secrets or long-lived tokens. Every action
MUST be attributable to an identified person, including actions an agent
performs on their behalf. Data MUST stay on infrastructure controlled by
the server operator. The system MUST treat content written by people and
agents as untrusted input. It must validate that input, limit its authority,
and prevent it from acting as a privileged instruction.

### IV. Tests first and correctness under concurrency

Tests MUST precede the implementation and fail for the intended reason
before production code is added. Every change follows the red, green,
refactor cycle. Behavior that depends on concurrent access, resumption,
deadlines, or failures MUST have tests that reproduce these conditions and
verify the expected invariants. Untested assumptions about concurrency or
recovery block delivery.

### V. Observable and documented

Each component MUST emit the traces and metrics needed to understand its
state, errors, and performance in operation. Names, attributes, and
cardinalities MUST keep this information usable. Documentation MUST live in
the repository. Every pull request that changes behavior MUST update the
relevant documentation. Delivery requires enough information in the
repository to understand and observe the change.

## Cross-cutting requirements

- Agent interfaces MUST have an explicit, versioned contract. A feature MAY
  also offer human-readable output. That output MUST NOT be its only interface.
- Human views MUST expose the source, actor, status, and outcome of agent
  actions without requiring privileged access to the agent’s internal state.
- Identities and permissions MUST be individual, narrowly scoped, and
  short-lived. Audit logs MUST link each action to the person and agent.
- Data, backups, logs, and telemetry MUST remain in systems controlled by
  the server operator. Proposals for external dependencies MUST show how
  they meet this requirement.
- The system MUST validate untrusted input at its boundaries. Such input
  MUST NOT directly determine a command, permission, or privileged request.

## Delivery workflow

1. The plan author MUST describe the verified need, the smallest sufficient
   design, new dependencies, and the rationale for added complexity.
2. The implementer MUST add acceptance and regression tests before production
   code and retain evidence that the tests failed for the intended reason.
3. The implementer MUST add only the code needed to pass the tests, then
   simplify it without weakening the guarantees.
4. The reviewer MUST check programmatic contracts, human visibility,
   attribution, trust boundaries, and relevant concurrency and failure cases.
5. The implementer MUST include affected documentation, traces, metrics,
   operating procedures, and recovery procedures in the same pull request.
6. The reviewer MUST withhold approval until the required tests pass and
   any conflict with the constitution has been resolved in the implementation
   or through a ratified amendment.

## Governance

This constitution takes precedence over other project practices, conventions,
and instructions. Plans, specifications, and pull requests MUST explicitly
check compliance with these principles. Reviewers MUST reject changes
incompatible with the ratified version.

Propose each amendment in a pull request with an architecture decision record
covering context, decision, consequences, and any migration plan. An amendment
takes effect only after approval and merge. Any normative exception requires
an amendment, including a temporary exception.

The constitution follows semantic versioning.

- MAJOR removes or incompatibly redefines a principle or governance rule.
- MINOR adds a principle, a normative section, or a substantial extension.
- PATCH clarifies or corrects wording while preserving obligations.

Each amendment MUST update the version and modification date. Its pull request
MUST also check repository documents that apply the constitution and identify
necessary updates or migrations.
