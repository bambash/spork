# D36: A LAN gateway without a key

Date: 2026-12-19

## Decision

The gateway may bind an address that other machines reach with `gateway.lan` true and no API key, until keys exist. The workbench sets `gateway.lan` from the address that the user chooses.

## Why

The owner wants other machines to reach the served model now, and keys are a feature of their own. The Settings page says in plain words that every machine on the network can then use the loaded model, and that Windows may ask whether Spork may use the network.
