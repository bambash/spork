# D98: The guard test compares each allowed write

Date: 2026-12-21

## Decision

Adds to D92. The guard compares the text of each allowed write, the fields of each plain file, and the callers of a plain writer that takes any bytes. A write function of `store` is called directly or through an unexported struct field. A write to the settings file of another program keeps the access rights of the file. A file that gets a gateway key is owner only until Undo, which puts the recorded rights back. Apply and Undo first remove the temporary files that Spork left in that folder, at any age.

## Why

A count does not show that one write replaced another. A key in a file that other accounts can read is no secret. The content is written owner only before the rights come back, so a crash leaves the file too closed and never too open. One lock covers these writes, so a temporary file there is a leftover.
