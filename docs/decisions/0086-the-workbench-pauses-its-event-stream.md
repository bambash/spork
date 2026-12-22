# D86: The workbench pauses its event stream

Date: 2026-12-21

## Decision

The workbench pauses its event stream on `pagehide`, and when its tab has been hidden for 30 seconds. It opens the stream again on `pageshow` and when the tab shows, after a new session proof, and then reads every query again.

## Why

A browser allows six HTTP/1.1 connections to one origin for all its tabs together, and each open page holds one for its stream. Six kept or open pages took every connection, so the next page waited 12 s for a request and then showed that Spork does not answer. A page that nobody sees needs no live events, and the daemon keeps none to replay, so the page reads its state again when it shows. The 30 s wait keeps a quick switch of tabs from closing the stream.
