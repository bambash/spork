# D99: Chat settings are stored with the conversation

Date: 2026-12-21

## Decision

The settings of a conversation are stored with it. A save that leaves them out keeps them.

## Why

A page that was open during an update does not know them and would erase them.
