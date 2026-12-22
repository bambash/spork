# D3: Separate listeners for control and gateway

Date: 2026-12-18

## Decision

Two listeners: control on 7776 (loopback only), gateway on 7775.

## Why

Exposing the API to the LAN must never expose the admin surface. 7775 spells SPRK on a phone keypad.
