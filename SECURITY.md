# Security policy

## Reporting a vulnerability

Please report a vulnerability privately through GitHub's private
vulnerability reporting:
<https://github.com/SukramJ/go-modbus/security/advisories/new>
(the repository's **Security** tab, **Report a vulnerability**). Do not
open a public issue, pull request or discussion for it.

Include the version (`go list -m sukramj.dev/go-modbus` in the consuming
module), what an attacker needs (a device under their control, a position
on the network path, access to the calling code) and the bytes or steps
that reproduce it. A failing test against `modbustest` or a hex dump of the
frames is the most useful form.

A fix is released as a new version; the advisory is published with it.

## Supported versions

Only the newest release receives fixes. The library is v0.x; consumers pin
an exact version.

## Trust model

The calling code is trusted; everything on the other end of the socket is
not. The Modbus device or gateway, and anything on the network path to it,
is assumed hostile. In scope:

- a frame that makes the client panic, hang past its deadline, read more
  than one frame or allocate more than one frame (260 bytes) per
  transaction;
- a frame that makes the client return values or an FC06 success the
  frame does not carry, or keep a desynchronised connection;
- the release and CI workflows of this repository.

Out of scope, because the protocol cannot provide it: Modbus/TCP has no
authentication or integrity protection, so anyone on the path can read and
forge register values and FC06 echoes, and a device can answer a request
before it is sent (`README.md`, "Behaviour worth knowing"). Put devices on
a trusted network segment or behind a TLS-terminating gateway.
`modbustest` is a test helper that trusts its input and listens on
loopback only; it is not a production server.
