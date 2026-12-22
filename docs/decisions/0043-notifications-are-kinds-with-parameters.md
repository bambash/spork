# D43: Notifications are kinds with parameters

Date: 2026-12-19

## Decision

The daemon keeps the notifications of the workbench and sends each as a kind with parameters. The workbench writes the words. A key per fact stops duplicates, and a dismissed key is remembered for 30 days.

## Why

The words follow the string table and plain speech, and no text of the server is shown as markup. A check that runs every day must not raise the same fact every day.
