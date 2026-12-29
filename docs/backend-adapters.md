# Host-owned upstream adapters (Host API 3.0)
Upload the **installed executable** `.ldplugin`, not its manifest alone. Legacy
native drivers and Host API 2.x retain their existing contracts. The theme
renders forms and results. The guest never returns HTML or a login session,
changes a local account, marks an order paid, or writes directly to DNS/SQL.

## Install and trust
1. Build a reactor implementing the documented `alloc` / `invoke` ABI. Choose
   exactly one backend capability. Include inert, empty `config.schema.json`;
   no personal scope, raw sockets, filesystem, or generic host permissions.
2. Administrator reviews the package SHA-256, methods, destinations and data
   in the import dialog. This only installs the artifact, paused. New registrar
   and OAuth packages also appear in their corresponding provider lists.
3. Configure the registrar API key or OAuth client ID and client secret, then
   explicitly enable the provider. Credentials use the existing encryption
   key and are bound to package identity and approved endpoints. The original
   secret is not returned in admin/member APIs and is never placed in WASM
   memory. `permissions.secrets:true` remains unsupported: it is not required
   to enter an upstream credential. An OAuth connection already bound to users
   cannot be silently replaced. Remove bindings and pause before uninstall.
4. Bind a registrar's exact advertised suffix to a root. Members see the
   public provider name and optionally a form at checkout, not endpoints
   or credentials. Both paid and free registrations must confirm the form
   before a write.

## Registrar
See [the working registrar example](../plugins/wasmplugin/examples/backend-adapter/).
Each host invocation carries `{action,input,config:{}}`, with the authorized
FQDN, requested nameservers, and (create only) validated per-order fields. The
guest may inspect/reject the request, then call the single-use
`lezi_host_v2.call` with `{"method":"upstream.forward","params":{}}`. A guest
returns `{"ok":true}` after a successful broker call. Returning success alone
is not sufficient. Standard proof is validated by the host, independently of
guest output. No operation is available through a generic manual task endpoint.

* `GET state?domain=<fqdn>`: returns `domain`, `state` (absent, pending, active)
  and an opaque, nonempty revision. An active state must include `owner_ref`
  and 2–8 distinct `nameservers`; a created resource also echoes the exact
  `creation_intent` sent at create time. New registrations do not adopt unrelated
  active resources or fulfill a different paid order for the same name.
* `POST create` / `set_ns` / `release`: JSON includes `protocol:1`, `action`,
  `domain`, provider-scoped `owner_ref`, `if_revision`, `idempotency_key`;
  create adds `creation_intent` and `parameters`. Create/set_ns include the
  host-validated nameservers. Credentials are inserted as a scoped Bearer
  header only for this approved host; all registrar endpoints must be on
  that one public HTTPS origin. Ensure your upstream enforces compare-and-set
  on revision, stable owner binding and idempotency, not just HTTP acceptance.
* A fresh independent GET after the single write must confirm revision, current
  owner/NS and the original create intent. Pending, timeout, or a mismatched
  receipt is not success. A pre-dispatch fence in PostgreSQL survives a host
  transaction rollback or process exit. Repeating the same request reconciles
  via GET; it never blindly repeats an ambiguous POST. A different intent is
  blocked while the earlier one is unresolved. A non-authoritative correction
  to state will not clear the fence: verify at the provider with the operator.
  The automated scanner never calls release.
* To adapt a different REST field vocabulary, declare e.g.
  `backend.field_aliases={"domain":"fqdn","owner_ref":"account","nameservers":"delegation"}`.
  The executable selects that wire profile per invocation with
  `upstream.forward({"use_field_aliases":true})`. Only digest-reviewed
  key names change; authoritative field values remain bound to the host's order.
  For incompatible semantics, use a connector implementing the described
  upstream contract. There is no arbitrary request templating or unrestricted
  third-party registrar support.

Unrelated external business logic, plugin HTML and ownership mutations cannot
be added via the package. A confirmed registration and the host's subsequent
local DNS configuration are separate outcomes; check local DNS sync status.
A domain transfer or manual upstream reassignment needs a separately verified
owner transition, not an inferred delegation change.

## OAuth
Use the distinct, digest-bound authorize / token / userinfo HTTPS addresses.
The host creates state and PKCE S256, validates the callback and initiates
`oauth.verify`. Raw code, verifier, client secret, access token and userinfo
never enter the guest. Only the token endpoint receives the code/verifier and
client authentication; only userinfo receives its access token. The host reads
the canonical nonempty OIDC-style `sub` and email from the configured endpoint.
A new binding requires the site's own email challenge even when the provider
asserts verified email; an existing active binding uses provider+subject.
This is OAuth authorization-code + JSON userinfo, not generic OIDC discovery,
ID-token or custom assertion support. No application can return a local session.

## Packaging / operations
Examples use reserved example.net URLs, contain no credentials, and are for
local synthetic tests. `python3 plugins/wasmplugin/examples/backend-adapter/build.py`
deterministically reproduces their genuine WASM and bundles. Host API 3.0 also
defines a typed backend.payment dispatch ABI; the [checkout/payment integration](payment-adapters.md) binds orders and signed provider queries to that protocol. A WASM module alone cannot mark a payment.

Apply the application's migration 000050 after 000049 in the combined release.
Existing receipts/grants/packages are not migrated automatically. Rollback
refuses to discard installed backend packages, order snapshots or unresolved
dispatches. Only PostgreSQL supports independent durable dispatch inside
an existing fulfillment transaction. No production credential or DNS call is
necessary to run the included synthetic regressions.


**Lifecycle boundaries.** A registrar must support a verified account transfer
before a domain can move to another account. This ABI does not, so the host
rejects the transfer without changing local ownership. Renewing a hosting term
on this site does not renew an upstream registrar term: there is no upstream
renewal event in this protocol.
