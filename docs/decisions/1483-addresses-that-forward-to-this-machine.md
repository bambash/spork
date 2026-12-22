# D1483: Addresses that forward to this machine

Date: 2026-12-22

## Decision

Adds to D29, D37, D40, and D61. The setting `network.addresses` names at most 8 further private
IPv4 addresses at which other devices reach this machine. The `Host` check, the `Origin` check
and the shown addresses of both listeners use them, and so does the workbench certificate. A
listener on loopback ignores them. Spork reads them at its start.

A request under a further address never counts as a request of this machine, also when it comes
from a loopback address. On the control port, it needs HTTPS.

On the network, a refused `Host` gets a message that names the setting, and no interface address and
no further address.

## Why

Under the default network of WSL2, another device reaches Linux through a port that the owner
forwards on Windows, and the address of Windows is no address of the Linux system. The owner alone writes the config file, so an address there is as
trusted as an interface address. A page that points its own name at Spork still sends that name,
and the check refuses it.

A port that Windows forwards to its own loopback address can reach Spork from loopback. The
remote address then says "this machine" for every device.

A page can read the answer to its own name. A list of addresses there would show it the network.

## Rejected

- Host names: a name can point anywhere, and the certificate names no host.
- A wildcard, or no `Host` check: DNS rebinding then reaches the listener.
- `X-Forwarded-*` headers: any client can send them, and a forwarded TCP port adds none.
- The mirrored network of WSL2 as the only way: it needs a change of the WSL settings.
- One setting for each listener: both are behind the same address.
- The addresses as part of the interface list: a request from them would count as local.
