# D83: When a program folder is open to change

Date: 2026-12-21

## Decision

A folder that Spork runs programs from (the home, `engines\` and `tools\`) is open to change when another account owns it, or when an allow entry for another account holds a right to write, delete, or change the list or the owner. Inherited and inherit-only entries count. An entry for CREATOR OWNER does not, and a deny entry is not subtracted. On Linux, the folder is open to change when its owner is not the user or root, or when its mode has a group or other write bit. A link is read as itself and as the folder that it leads to. Doctor (`home-access`) reports a folder open to change as a fail, and a read right for another account, or a list that cannot be read, as a warning.

## Why

Spork starts these programs as the user. An account that can change them runs code as the user. One list per folder is cheap and needs no walk.
