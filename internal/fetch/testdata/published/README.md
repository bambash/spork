# Published test vector

These files come from the Basalt release v0.8.0. No code of Spork made them.

| File | Source |
| --- | --- |
| `basalt-v0.8.0-release.json` | https://github.com/jesdga95/basalt/releases/download/v0.8.0/release.json |
| `basalt-v0.8.0-release.json.minisig` | https://github.com/jesdga95/basalt/releases/download/v0.8.0/release.json.minisig |
| `basalt.pub` | The key line of the Basalt release signing key. It equals `ReleasePublicKey` in `internal/engine/basalt/install.go`. |

The `.gitattributes` file keeps Git from changing the line endings of these files. A
changed byte breaks the signature.
