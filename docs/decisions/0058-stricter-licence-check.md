# D58: Stricter licence check

Date: 2026-12-20

## Decision

Replaces the CI sentence of D16. The licence check also fails on a licence file whose text matches no template in `tools/notices.py` and no digest in `tools/allowed-licences.txt`, on a `no-text` or `exact-text` line that no component uses, and on a `NOTICE` file of a component that is not under Apache-2.0.

## Why

A licence text that no rule matches is a licence that nobody has reviewed. An unused exception is a stale one. A `NOTICE` file adds terms only under Apache-2.0, so another licence with one needs review.
