# HDR protocol draft: drawable-bound color descriptions

**Status: proposal only — not an agreed wire protocol.**

This document records a candidate v1 direction for discussion and for implementing
the Go client/testbed first. It deliberately does not assign extension opcodes,
wire structs, or protocol numbers. Those must be fixed only after the semantics
below are reviewed and agreed.

## Context and scope

The Xserver currently has EDID-side HDR capability parsing work, but no complete
client-facing HDR protocol or end-to-end HDR rendering path. The Go library
(`X11Libre/go-x11proto`) is the protocol testbed. Its `xts/` package opens a
real X11 connection and checks server replies, and can run against a freshly
built server through `contrib/xts/run-xts.sh`.

The already-merged Unix FD send support (#7, commit
`af7e568c1df0828f8198f743a50657642119bbc3`) is a transport primitive:
requests can carry SCM_RIGHTS descriptors. It does not itself define HDR
semantics. The separate receive-FD FIFO proposal (#11) is not a prerequisite
for the initial client-to-server buffer submission path and remains outside
this draft.

### Proposed v1 boundaries

- Describe the **interpretation of pixel values** independently of their
  storage format.
- Attach that description to an X drawable: a Window or Pixmap.
- Keep a description immutable after creation. Changing the description means
  creating a new one and rebinding the drawable.
- Limit v1 to static colorimetry / mastering metadata. Per-frame or dynamic
  metadata is out of scope.
- Do not require a new FD transport mechanism. Where a client submits a
  buffer backed by an FD, use the existing request-scoped FD transport and
  the relevant buffer-import extension. The pixel storage format and the
  drawable's color interpretation remain separate pieces of information.
- Do not make an X server silently tone-map, change the output mode, or infer
  HDR merely from a 10/16-bit storage format.

## Candidate object model

### ColorDescription resource

A client creates an immutable ColorDescription resource containing the source
color interpretation. Candidate fields are:

- RGB primary chromaticities and white point;
- transfer function / EOTF, using protocol-defined enum values;
- luminance information, with explicitly defined units and fixed-point
  representation;
- optional static mastering/content-light values, with separate validity
  indication so that an absent value is not confused with zero.

The exact field set and numeric encoding are intentionally unresolved. The
protocol should prefer standardized, named encodings where possible and avoid
an extensible bag of loosely typed properties.

### Drawable association

A Window or Pixmap may reference one ColorDescription. The candidate API shape
is conceptually:

- create a ColorDescription;
- set or replace the ColorDescription associated with a Drawable;
- query the current ColorDescription of a Drawable;
- clear the association to restore the protocol-defined default (SDR / no
  explicit description);
- destroy the client-owned ColorDescription resource.

These are semantic operations, not proposed request names or wire layouts.

The server must define resource lifetime precisely. In particular, destroying
the client resource while a drawable still references it must not leave a
dangling pointer. A reference-counted server object, or equivalent X resource
lifetime semantics, is appropriate. Whether the client may query a description
after destroying its resource handle needs to follow the selected lifetime
rule.

A child Window should not silently inherit a parent's explicit description
unless that inheritance is deliberately specified. Pixmaps must be independently
queryable because they may be used as intermediate render targets and later
copied/composited into windows.

## Compositor and legacy-client behavior

The ColorDescription is an assertion by the client about the values it submits;
it is not proof that the content is HDR and must not itself trigger a global
display-mode change.

A compositor that understands the protocol can query the drawable description
and decide whether and how to preserve, transform, composite, or tone-map it.
The protocol must not require an unaware compositor to do anything special:
legacy clients continue to have the existing SDR interpretation, and a client
that needs HDR presentation must be able to detect lack of support and choose
its own SDR fallback.

The server should not silently reinterpret an untagged drawable as HDR. The
precise discovery/opt-in mechanism (extension presence and version, plus
whether an explicit capability query is needed) remains to be specified.

## Separation from RandR and buffer storage

Three different facts must remain distinct:

1. **Buffer storage:** component layout, channel precision, and memory format
   (for example a linear FP16 format). This belongs to the buffer/pixmap import
   path.
2. **Drawable source description:** primaries, white point, transfer function,
   and static mastering/content-light information. This is the subject of this
   proposal.
3. **Output capability/state:** the monitor/CRTC colorspace, bit depth, and
   supported output EOTFs. This belongs to RandR / output capability discovery
   and must not be inferred from a drawable's source description.

The RandR representation and the policy for selecting an output mode are
separate design work. A client setting a drawable description must not
implicitly request a monitor mode switch.

## Validation and policy

- Validate enum values, finite/range-limited chromaticities, luminance
  relationships, and reserved bits before accepting a description.
- Define units and rounding once; do not use implementation-dependent floats
  on the wire.
- Treat client-supplied metadata as untrusted input. It may guide a compositor,
  but must not bypass normal access control or force a privileged output mode.
- Define whether invalid or unsupported metadata is rejected, and make the
  error behavior consistent for create, set, and query operations.
- Define whether a Window can reference a description created by another
  client; normal X resource access rules should apply.

## XTS plan (Go testbed)

The protocol test belongs in `X11Libre/go-x11proto/xts/`, alongside the live
wire-protocol tests. It should use the raw request/reply layer rather than a
client-side color-management wrapper, so it tests the actual wire contract.

The test should be compiled by the normal `go test ./xts/...` run. Execution
must be explicitly opt-in until an HDR-capable server is available:

- without `XTS_HDR=1`, the HDR test reports **SKIP**;
- with `XTS_HDR=1`, absence of the HDR extension or an unsupported version is
  a **FAIL**, not a skip, so an explicitly requested HDR run cannot go green
  without exercising HDR;
- CI's normal Xvfb/Xephyr jobs do not set `XTS_HDR`;
- a future dedicated/manual CI job can set `XTS_HDR=1` and point
  `XTS_XSERVER` at a real HDR-capable server build.

Once the wire contract is fixed, the live test should cover at least:

1. extension presence and version negotiation;
2. create/query round-trip for a known static color description;
3. binding and querying on both a Window and a Pixmap;
4. replacing and clearing a binding;
5. isolation between two drawables;
6. malformed values and invalid resource IDs returning the specified errors;
7. resource destruction and drawable lifetime behavior;
8. little- and big-endian clients (the harness already runs both against a
   spawned server).

Do not treat Xvfb or Xephyr as HDR-capable merely because the test harness can
launch them. They remain useful for compilation and for proving that the
opt-in test skips cleanly when not requested.

### Existing FD transport regression coverage

The Go XTS suite already contains `xts/shm_fd_test.go`, which exercises
MIT-SHM AttachFd over a local Unix socket, then performs ShmPutImage and checks
the resulting pixel with GetImage. That is useful end-to-end coverage for the
request-scoped SCM_RIGHTS transport. It is not an HDR test and should remain a
separate transport regression test.

## Open decisions before freezing the wire protocol

1. Final extension name and versioning policy.
2. Exact ColorDescription fields, enum values, fixed-point formats, units, and
   validity flags.
3. Exact resource lifetime semantics, including destroy-while-bound behavior.
4. Whether descriptions may be shared across clients under normal X resource
   access control.
5. The precise compositor discovery/opt-in and unsupported-server fallback.
6. RandR output colorspace / bit-depth / EOTF representation and mode policy.
7. Metadata provenance and compositor policy, including whether the protocol
   needs to distinguish client-provided from server-derived descriptions.
8. The request/reply/error wire layouts and byte-swap behavior.

Until these are resolved, this document is a design aid, not a normative
specification and not an implementation commitment.
