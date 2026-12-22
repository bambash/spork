# D40: The control listener on the network

Date: 2026-12-19

## Decision

Replaces the loopback-only rule of D3 for the control listener. The control listener may bind every IPv4 address with `control.host` = `0.0.0.0`, `control.lan` true and a workbench password; a start without a password falls back to `127.0.0.1` and reports it. A device on the network signs in with the password. A session made on the network cannot change the workbench address or the password, and setting or clearing the password ends every such session. There is no TLS.

## Why

The owner wants the workbench on other devices without a command on the machine. A password is the least that keeps the admin surface from every device on the network, and a slow salted hash makes a copied file slow to crack. A session made on the network is limited so that a password read off the network cannot lock the owner out. TLS needs a certificate that a browser trusts on a local address, which is a feature of its own.
