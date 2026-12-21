# Changelog

## [0.2.0](https://github.com/bambash/spork/compare/v0.1.0...v0.2.0) (2026-12-21)


### Features

* **api:** add the prep routes and start the prep service ([#132](https://github.com/bambash/spork/issues/132)) ([1d418eb](https://github.com/bambash/spork/commit/1d418eb41d014fe20804c3ab8b02d696aff2d742))
* **bench:** keep the load time with each benchmark run ([#102](https://github.com/bambash/spork/issues/102)) ([945c62f](https://github.com/bambash/spork/commit/945c62ff18dae598d8d807dc4eaa8bedc43ea9f2)), refs [#96](https://github.com/bambash/spork/issues/96)
* **bench:** make a device report from benchmark runs ([#90](https://github.com/bambash/spork/issues/90)) ([f6a876c](https://github.com/bambash/spork/commit/f6a876c83763e43705d8a265cc890699c98f8892)), refs [#6](https://github.com/bambash/spork/issues/6)
* **cli:** show and export the certificate of the workbench ([#139](https://github.com/bambash/spork/issues/139)) ([168a964](https://github.com/bambash/spork/commit/168a9646a0e086af021f99eb0cba30495dc1f5f6))
* **daemon:** name the program that holds a port in port_in_use ([#103](https://github.com/bambash/spork/issues/103)) ([67ac844](https://github.com/bambash/spork/commit/67ac844219dcd98a74cad8bb3aed2cb8a50e408d)), refs [#32](https://github.com/bambash/spork/issues/32)
* **daemon:** say that a GGUF file is cut short, and read a set again when a file of it changes ([#101](https://github.com/bambash/spork/issues/101)) ([244f858](https://github.com/bambash/spork/commit/244f858c86f415385ff6782046120c6004cffe51)), refs [#100](https://github.com/bambash/spork/issues/100)
* **daemon:** serve the workbench over HTTPS on the network ([#137](https://github.com/bambash/spork/issues/137)) ([9f0dbbd](https://github.com/bambash/spork/commit/9f0dbbdab5718928b1015d0af1c4dc0632ba50f0))
* **fetch:** lock a download and an unpack across processes ([#110](https://github.com/bambash/spork/issues/110)) ([cd44c88](https://github.com/bambash/spork/commit/cd44c88ef78e02eca4c04adc131cf3e20dfaee5f)), refs [#33](https://github.com/bambash/spork/issues/33)
* **gguf:** find a GGUF file that is cut inside its tensor data ([#98](https://github.com/bambash/spork/issues/98)) ([a3336b1](https://github.com/bambash/spork/commit/a3336b1c79084b6669de73ca3577619ff1b41010)), refs [#39](https://github.com/bambash/spork/issues/39)
* **integrations:** add Hermes Agent with a YAML editor ([#118](https://github.com/bambash/spork/issues/118)) ([1ada8bc](https://github.com/bambash/spork/commit/1ada8bcf49fb90bec13a613a4f42ef0260c474b3))
* **integrations:** add Pi and OpenClaw to the setup and spork launch ([#111](https://github.com/bambash/spork/issues/111)) ([6b83d79](https://github.com/bambash/spork/commit/6b83d79f485e254595758e0c7f491ed6be4f6cd9))
* **notify:** tell the user when a newer release of Spork is out ([#113](https://github.com/bambash/spork/issues/113)) ([9dea643](https://github.com/bambash/spork/commit/9dea64378d2451478d2eca579c2c36ac1f3bc0b3))
* **prep:** convert a model into a Basalt pack as a job ([#115](https://github.com/bambash/spork/issues/115)) ([bc6d944](https://github.com/bambash/spork/commit/bc6d944a37e8e5b90c31caaf054f06d743fcc464))
* **prep:** download the pinned converter of the installed Basalt ([#125](https://github.com/bambash/spork/issues/125)) ([2fcb319](https://github.com/bambash/spork/commit/2fcb3195c5c558b25604b9dd2c7a9355384bdda5))
* **tlscert:** make a certificate authority and a workbench certificate ([#129](https://github.com/bambash/spork/issues/129)) ([fcdcd28](https://github.com/bambash/spork/commit/fcdcd28d27c6c3c5cecc41eaf0a5125a562c3439))
* **web:** add the Prep section to the Models page ([#126](https://github.com/bambash/spork/issues/126)) ([afeb886](https://github.com/bambash/spork/commit/afeb886d6b9aa592389bbbf6c1d4044f67c4be9b))
* **web:** show a newer release of Spork in the notifications and beside the version ([#117](https://github.com/bambash/spork/issues/117)) ([d9d6419](https://github.com/bambash/spork/commit/d9d641998209c929bd1621bba56bda6d2eaf13da)), refs [#109](https://github.com/bambash/spork/issues/109)
* **web:** show the certificate of the workbench and drop the plain-HTTP warnings ([#140](https://github.com/bambash/spork/issues/140)) ([0a0f04d](https://github.com/bambash/spork/commit/0a0f04d1d90c9dfae13b7638fd4ddf9510d6d8fb))


### Fixes

* **api:** give a session its rights by how it signed in and how it asks ([#128](https://github.com/bambash/spork/issues/128)) ([f6eff5d](https://github.com/bambash/spork/commit/f6eff5da088cae9c7bcc95f391d37b68aebc0e25)), refs [#116](https://github.com/bambash/spork/issues/116)
* **api:** let a session of the network manage Spork, not the machine ([#121](https://github.com/bambash/spork/issues/121)) ([dd0f57b](https://github.com/bambash/spork/commit/dd0f57bad8404e336900f0ef439ab5049a2e4ae6))
* **api:** require a session of this machine to change the engine and model folders ([#119](https://github.com/bambash/spork/issues/119)) ([77f2902](https://github.com/bambash/spork/commit/77f29020b3c105c39aece986fb074b58b33a1c3b))
* **api:** save the settings and config set in one locked step ([#141](https://github.com/bambash/spork/issues/141)) ([51941f7](https://github.com/bambash/spork/commit/51941f77817065a21bee2cdd782aca63cfb6be8d)), refs [#50](https://github.com/bambash/spork/issues/50)
* **cli:** remove stale demo folders, sign in beside the demo daemon, and correct the help ([#26](https://github.com/bambash/spork/issues/26)) ([e54d0d0](https://github.com/bambash/spork/commit/e54d0d037b2dd1f866086bf5885ed8d33483ef88))
* **cli:** say which fingerprint to compare and that the workbench uses HTTPS ([#145](https://github.com/bambash/spork/issues/145)) ([b91a9c3](https://github.com/bambash/spork/commit/b91a9c33513184dda331d60f44f7ac489e144458))
* **config:** take one lock for every change of the config file ([#135](https://github.com/bambash/spork/issues/135)) ([7f49770](https://github.com/bambash/spork/commit/7f497704fc8778862b0cf7f84bac42b49ea46465))
* **daemon:** change the config file in one locked step ([#136](https://github.com/bambash/spork/issues/136)) ([dbeda36](https://github.com/bambash/spork/commit/dbeda36c7c83ad4559bf64edb80be2af9bf2f206))
* **downloads:** clean up a lock file that a crash leaves behind ([#134](https://github.com/bambash/spork/issues/134)) ([419e973](https://github.com/bambash/spork/commit/419e973a0870d49351ebbc6c86f07ca8f811a85f)), refs [#112](https://github.com/bambash/spork/issues/112)
* **enginemgr:** refuse a library of the wrong size before it is written ([#25](https://github.com/bambash/spork/issues/25)) ([82f8435](https://github.com/bambash/spork/commit/82f8435a3824b953fb10a972479ec7f76d6a9ef1))
* **fleet:** refuse a model load while a prep job runs ([#144](https://github.com/bambash/spork/issues/144)) ([ee35d8a](https://github.com/bambash/spork/commit/ee35d8ad288d5f4d83fb64e718ac8016e7339be3)), refs [#133](https://github.com/bambash/spork/issues/133)
* **fleet:** save the state stopping before the watcher stops the engine ([#123](https://github.com/bambash/spork/issues/123)) ([7d38a76](https://github.com/bambash/spork/commit/7d38a7639f2913905ed32fb70d9e5ad57b728fad)), refs [#120](https://github.com/bambash/spork/issues/120)
* **licence:** accept a licence file only when its whole text is allowed ([#94](https://github.com/bambash/spork/issues/94)) ([dc803ce](https://github.com/bambash/spork/commit/dc803cedf211aa1f5f907c44bdd8735c30b819ef)), refs [#53](https://github.com/bambash/spork/issues/53)
* **prep:** check the fleet again before the converter starts ([#138](https://github.com/bambash/spork/issues/138)) ([6c17237](https://github.com/bambash/spork/commit/6c17237e718fa5c664b96a7604249c712d3f3ff7))
* **release:** name the schema of the locale manifest as winget does ([#47](https://github.com/bambash/spork/issues/47)) ([b70a90a](https://github.com/bambash/spork/commit/b70a90a5f0f57e0c4a5e233576e22ee29c1691fc)), refs [#40](https://github.com/bambash/spork/issues/40)
* **tools:** close the review items of the link and licence checks ([#106](https://github.com/bambash/spork/issues/106)) ([b37c485](https://github.com/bambash/spork/commit/b37c4850dcdcf7e742c127c9eee11a9a02a7ba22))
* **tools:** count a sentence after a link, and allow a plural acronym in a heading ([#114](https://github.com/bambash/spork/issues/114)) ([1dfb62e](https://github.com/bambash/spork/commit/1dfb62e792eea37f7f914c3aa33e19d17f910cb2))
* **winsys:** wait for a transient lock file that its holder is removing ([#127](https://github.com/bambash/spork/issues/127)) ([00a30ac](https://github.com/bambash/spork/commit/00a30acf8bd1b4f146c141eee37d8e8c492a0352)), refs [#124](https://github.com/bambash/spork/issues/124)

## 0.1.0 (2026-12-20)


### Features

* **enginemgr:** download the cuBLAS libraries for a first install of Basalt ([#12](https://github.com/bambash/spork/issues/12)) ([f31518c](https://github.com/bambash/spork/commit/f31518c818be4c0bf453538aa06de98f9570e370))
* **recipe:** propose launch settings from the machine and the model ([#22](https://github.com/bambash/spork/issues/22)) ([c38ae74](https://github.com/bambash/spork/commit/c38ae746c9c12079a2b3ab99694cbf9745472599))


### Fixes

* **cli:** give demo mode a home folder and ports of its own ([#11](https://github.com/bambash/spork/issues/11)) ([a55a27f](https://github.com/bambash/spork/commit/a55a27fe174128423c978ea62eb2b921bf936c35))
