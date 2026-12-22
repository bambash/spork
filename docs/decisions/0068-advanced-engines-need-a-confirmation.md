# D68: Advanced engines need a confirmation

Date: 2026-12-21

## Decision

An engine whose install is large or runs third-party code is advanced, and its channel says so with `needs_confirm`. The API refuses an install of such an engine with 409 `engine_install_unconfirmed` unless the request carries `confirm: true`. The refusal comes before the feed is read and before any job starts. The releases answer carries the facts of the install: the download, the disk space, the time, the hosts and whether the packages are pinned by version only. A one-click update (D48) sends no confirmation, so for such an engine it ends in this refusal.

## Why

5 GB and code from several hosts deserve one look before they arrive. A request that carries no confirmation must not install such an engine, so the check sits in the API's installer and not in the page.
