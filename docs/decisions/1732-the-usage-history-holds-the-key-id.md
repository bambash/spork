# D1732: The usage history holds the key ID

Date: 2026-12-24

## Decision

Changes D1610, which left the key out of the usage history. The saved history has one row for each
hour, model, and key ID. The ID is empty for a request without a key. It is null in a row of an
earlier version, which kept no key.

`GET /api/v1/usage/history` gives the totals of each model in each hour, over all keys, as before. It
also gives the totals of each key over the whole span. The files hold no name and no value of a key.
The number of rows has no limit.

## Why

The request log holds the last 500 requests since Spork started, so it cannot give totals for a
longer span. A key ID is random bytes that are made apart from the value, so it gives nothing of the
key away. The key list and the daemon log show it already.

A null says that the key is not known. An empty ID would say that the request had no key, which can
be false for an old row.

A row exists only for a key and a model that had a request in the hour. A request with a wrong key
does not reach a model, so it adds no row.

## Rejected

- The key in each row of the hours of the answer: the answer grows with the number of keys, and a
  reader that expects one row for each hour and model breaks.
- The name of the key in the files: two keys can have one name, and the name is a text of the user.
- A limit on the rows of an hour: the requests over the limit would have no key.
