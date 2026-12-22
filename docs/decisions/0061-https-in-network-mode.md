# D61: HTTPS in network mode

Date: 2026-12-20

## Decision

Replaces the sentence "There is no TLS" of D40, and the rule of D60 for a session of the network. In network mode the control listener serves HTTPS and plain HTTP on one port, chosen per connection; it answers plain HTTP only to this machine, sends a page load of another machine to HTTPS, and refuses every other plain request of another machine with `https_required`. Spork makes a certificate authority of its own in the run folder, limited by name constraints to private IPv4 addresses and to no host name, and issues the workbench certificate from it for the private IPv4 addresses of the machine and `127.0.0.1`, again on a connection to a new address and 30 days before its end. A session made over HTTPS has every right of a session of this machine. A network session made over plain HTTP before this change ends. Spork installs no certificate and changes no setting of the system.

## Why

The owner wants the full workbench on other devices. One port keeps the address, the firewall rule, the run file and the command line. A device that trusts the authority once stays trusted when the address changes. The name constraints keep a copied key from vouching for any site of the internet.
