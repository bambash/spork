# Changelog

## [0.4.0](https://github.com/bambash/spork/compare/v0.3.0...v0.4.0) (2026-12-21)


### Features

* **doctor:** report a home folder that other accounts can change ([#237](https://github.com/bambash/spork/issues/237)) ([5b30d1f](https://github.com/bambash/spork/commit/5b30d1f27a4c7c76f54fbb7b940dd0e7a5c9bcda))
* **proc:** start an engine in a group and end its members with proof ([#236](https://github.com/bambash/spork/issues/236)) ([90b3f57](https://github.com/bambash/spork/commit/90b3f576feadc2172affebfa09aa9982c956b30b))
* **web:** keep setup choices and invite a new owner from Home ([#247](https://github.com/bambash/spork/issues/247)) ([f0f962a](https://github.com/bambash/spork/commit/f0f962af49d3e445c887610b11514c48b1b1a79c))
* **web:** show on the Serve page whether a model fits ([#231](https://github.com/bambash/spork/issues/231)) ([8e18ca3](https://github.com/bambash/spork/commit/8e18ca3298c09ef8aa411691c34cf7b5a8bbb376)), refs [#211](https://github.com/bambash/spork/issues/211)
* **web:** show on the setup load step whether the model fits ([#249](https://github.com/bambash/spork/issues/249)) ([5c20be1](https://github.com/bambash/spork/commit/5c20be1c68398ed6d6dbbc4c516921322cbef845)), refs [#67](https://github.com/bambash/spork/issues/67)


### Fixes

* **cli:** leave a draft model out of load, run and their completion ([#251](https://github.com/bambash/spork/issues/251)) ([0451779](https://github.com/bambash/spork/commit/0451779649c862f9a11ce04e3da145bb784aa5d4))
* **config:** refuse a home folder that other accounts can change ([#248](https://github.com/bambash/spork/issues/248)) ([cd91742](https://github.com/bambash/spork/commit/cd917423b26c1570dcc1ab1d45267f8d52dac357)), refs [#36](https://github.com/bambash/spork/issues/36)
* **daemon:** read the machine once at the start so the fit check has a profile ([#262](https://github.com/bambash/spork/issues/262)) ([e5b1599](https://github.com/bambash/spork/commit/e5b159935e3b1f2141173c8aa6093d9d861a7b46)), refs [#261](https://github.com/bambash/spork/issues/261)
* **engine:** write key files with the private write of store ([#235](https://github.com/bambash/spork/issues/235)) ([c1d0610](https://github.com/bambash/spork/commit/c1d0610c5c57a230a5a1945a88c5be54c5309477))
* **fit:** do not report a Basalt pack that loads as one that will not fit ([#257](https://github.com/bambash/spork/issues/257)) ([c23202f](https://github.com/bambash/spork/commit/c23202fc0d9ce40b698ff4100caa7e0cb8384e07)), refs [#254](https://github.com/bambash/spork/issues/254)
* **fit:** size the RAM tier of a Basalt pack from its placement and choose a step that helps ([#260](https://github.com/bambash/spork/issues/260)) ([e0d6620](https://github.com/bambash/spork/commit/e0d6620a3387d795b0d61824876fa778298684cb)), refs [#258](https://github.com/bambash/spork/issues/258)
* **fleet:** refuse to load a draft model alone ([#250](https://github.com/bambash/spork/issues/250)) ([0d13e70](https://github.com/bambash/spork/commit/0d13e701d157f2888051f9be450d67675b1aae0e))
* **fleet:** start each engine in a group and end what is left of it at a stop ([#253](https://github.com/bambash/spork/issues/253)) ([2c312e9](https://github.com/bambash/spork/commit/2c312e9dc2504a54d934c5f78dbf4b6e6024a6e2)), refs [#37](https://github.com/bambash/spork/issues/37)
* **gateway:** leave a draft model out of the models a client can ask for ([#234](https://github.com/bambash/spork/issues/234)) ([d1901bc](https://github.com/bambash/spork/commit/d1901bcf0163eb07a3471ae90cf2979f257f1500))
* **web:** free the event stream of a page that is hidden or put away ([#259](https://github.com/bambash/spork/issues/259)) ([357bedd](https://github.com/bambash/spork/commit/357bedd435e639803c69461244459e8f34fb432e)), refs [#256](https://github.com/bambash/spork/issues/256)
* **web:** show a draft model as a draft and offer no load for it ([#252](https://github.com/bambash/spork/issues/252)) ([08f0aa9](https://github.com/bambash/spork/commit/08f0aa9f3745b0f26899e456921375fb73a6de53)), refs [#46](https://github.com/bambash/spork/issues/46)

## [0.3.0](https://github.com/bambash/spork/compare/v0.2.0...v0.3.0) (2026-12-21)


### Features

* **advisor:** carry the advice on a failure and a refusal ([#191](https://github.com/bambash/spork/issues/191)) ([b8f4352](https://github.com/bambash/spork/commit/b8f4352bbb6058d6d659f082ce47f994365716c4))
* **advisor:** explain an engine failure and its next step ([#187](https://github.com/bambash/spork/issues/187)) ([e40fab1](https://github.com/bambash/spork/commit/e40fab18007c0a9df63b8e58306dc06ef5d1f3f2))
* **api:** add the wire type of a fit verdict ([#206](https://github.com/bambash/spork/issues/206)) ([eb955b8](https://github.com/bambash/spork/commit/eb955b873ab26006fd5d349e58e6035db989f131))
* **api:** answer whether a model fits before a load ([#221](https://github.com/bambash/spork/issues/221)) ([fd7fcde](https://github.com/bambash/spork/commit/fd7fcde8075340ce8d8ef5678ba998bf9ded2173))
* **api:** ask for confirmation before an advanced engine install ([#182](https://github.com/bambash/spork/issues/182)) ([b582b69](https://github.com/bambash/spork/commit/b582b699707d05f952c4c6a5c63b819c6a74e970))
* **api:** keep the choices of the first-run setup ([#230](https://github.com/bambash/spork/issues/230)) ([a697273](https://github.com/bambash/spork/commit/a697273d692d83dc698c6eecadf8bd6ecc242955))
* **api:** name the source and the checksum of an engine release ([#170](https://github.com/bambash/spork/issues/170)) ([2d8dde0](https://github.com/bambash/spork/commit/2d8dde0cf0befe510479a0fa2f36769f13df9553))
* **api:** send the bounds of JSON and path settings ([#162](https://github.com/bambash/spork/issues/162)) ([956a6c7](https://github.com/bambash/spork/commit/956a6c7f360b1abf62a446953a0f42666f7a282c))
* **catalog:** hold the coefficients of the fit model as data ([#205](https://github.com/bambash/spork/issues/205)) ([dfadac4](https://github.com/bambash/spork/commit/dfadac49533a881721dab884ca3bd2255b9a75b9))
* **catalog:** recommend the four official Basalt packs ([#229](https://github.com/bambash/spork/issues/229)) ([be8d02a](https://github.com/bambash/spork/commit/be8d02a930de6289e647f81965d09fecdbe9948c)), refs [#227](https://github.com/bambash/spork/issues/227)
* **cli:** chat with a model from a terminal ([#210](https://github.com/bambash/spork/issues/210)) ([8d6e9f5](https://github.com/bambash/spork/commit/8d6e9f5e7ad38aa80b3103a162e15c47a177e78d))
* **cli:** complete model names in the shell ([#217](https://github.com/bambash/spork/issues/217)) ([e56a00a](https://github.com/bambash/spork/commit/e56a00aee86e723b22130592514adb2215377733)), refs [#65](https://github.com/bambash/spork/issues/65)
* **cli:** load, unload and list models from a terminal ([#201](https://github.com/bambash/spork/issues/201)) ([9a40fd5](https://github.com/bambash/spork/commit/9a40fd56299a3a845d16837dcd1580e3e63093e8))
* **cli:** read the engine log of a model from a terminal ([#204](https://github.com/bambash/spork/issues/204)) ([d20c1b3](https://github.com/bambash/spork/commit/d20c1b3f7cd1d955a74c4fd7915cbdd9f5653140))
* **daemon:** record the fit facts of a model at scan time ([#213](https://github.com/bambash/spork/issues/213)) ([d17fbf2](https://github.com/bambash/spork/commit/d17fbf2dd64038d22251f14faa8336d907267092))
* **daemon:** record whether a library model is a draft ([#232](https://github.com/bambash/spork/issues/232)) ([703e76c](https://github.com/bambash/spork/commit/703e76ceb245e8c8037924c0a3cc4a35bf4c65e6))
* **doctor:** name an old driver and an update for each engine ([#203](https://github.com/bambash/spork/issues/203)) ([2096b90](https://github.com/bambash/spork/commit/2096b9063176964bc7042ea667e665dd6bb6d83a)), refs [#57](https://github.com/bambash/spork/issues/57)
* **doctor:** report the state of each engine ([#200](https://github.com/bambash/spork/issues/200)) ([9460821](https://github.com/bambash/spork/commit/9460821fcea77b30ec0b9def89bb8eba6280dbc3))
* **engine:** add bounded JSON and path settings ([#149](https://github.com/bambash/spork/issues/149)) ([496af36](https://github.com/bambash/spork/commit/496af36f9d3ea03e1f3da17322e2e5fd7603a3f1))
* **enginemgr:** install llama.cpp from the upstream and the Unsloth releases ([#156](https://github.com/bambash/spork/issues/156)) ([65daad3](https://github.com/bambash/spork/commit/65daad3bffebf9e67799f46cdbc19b571cdceedc))
* **enginemgr:** install the Windows on Arm64 port of vLLM ([#168](https://github.com/bambash/spork/issues/168)) ([3584100](https://github.com/bambash/spork/commit/35841003f1374afb48fc86cb186d09c0d90a9262))
* **enginemgr:** let a channel name its versions, its assets and extra archives ([#147](https://github.com/bambash/spork/issues/147)) ([b600603](https://github.com/bambash/spork/commit/b600603552432925e4fa4909d702a1b99edac8a7))
* **fetch:** read the SHA-256 digest of a release asset ([#148](https://github.com/bambash/spork/issues/148)) ([773ca3c](https://github.com/bambash/spork/commit/773ca3c03eea05f684a2835347231e06d39c73cf))
* **fit:** count unmodeled settings and read the machine from vitals samples ([#214](https://github.com/bambash/spork/issues/214)) ([c15f84d](https://github.com/bambash/spork/commit/c15f84d890da63d91f97a154e1af27d1a64d62b9))
* **fit:** say whether a model fits and which limit binds ([#202](https://github.com/bambash/spork/issues/202)) ([57e3bae](https://github.com/bambash/spork/commit/57e3bae8c0bc581816cec327f4633afd9be34a24))
* **fleet:** give the plan the folders of the listed models ([#161](https://github.com/bambash/spork/issues/161)) ([bba23fe](https://github.com/bambash/spork/commit/bba23fec9a04d98e7ba8120de73af555397359cb))
* **models:** know the architecture of a draft model ([#223](https://github.com/bambash/spork/issues/223)) ([80ccc9e](https://github.com/bambash/spork/commit/80ccc9ed98ea67566aec2ab12ac31e6fd465bd91))
* **prep:** convert NVFP4 checkpoints of the dense Qwen3.5 family ([#169](https://github.com/bambash/spork/issues/169)) ([b6dcc58](https://github.com/bambash/spork/commit/b6dcc585077ff6b5b85d7e8111233a6a6554f12b))
* **prep:** convert the NVFP4 release of Muse Glimmer 1.5 ([#172](https://github.com/bambash/spork/issues/172)) ([24707eb](https://github.com/bambash/spork/commit/24707eb0ec21bf159180c1be268e0f15f3e9c110))
* **prep:** refuse a checkpoint that lacks a file the converter needs ([#180](https://github.com/bambash/spork/issues/180)) ([f3d19e9](https://github.com/bambash/spork/commit/f3d19e9649e3af5f12933e9e190bb47121afc8a3))
* **ui:** wrap buttons, stack segmented options and stack item tables at narrow widths ([#174](https://github.com/bambash/spork/issues/174)) ([b025579](https://github.com/bambash/spork/commit/b025579863c3546c427c26acf215881756d14ef8))
* **vllm:** describe the release and the environment of the port ([#154](https://github.com/bambash/spork/issues/154)) ([7081753](https://github.com/bambash/spork/commit/7081753d5cac18c2814443319bf92808979f09ee))
* **vllm:** take the structured settings of a working start ([#155](https://github.com/bambash/spork/issues/155)) ([13d814c](https://github.com/bambash/spork/commit/13d814c2b19008da2ab76c5b857a04efed5e4209))
* **web:** add a setup page that walks through the first run ([#219](https://github.com/bambash/spork/issues/219)) ([b3f0230](https://github.com/bambash/spork/commit/b3f0230c9a76b89fc7d7a91153a6f6e5588b590a))
* **web:** confirm the vLLM install on the Engines page ([#185](https://github.com/bambash/spork/issues/185)) ([142ac69](https://github.com/bambash/spork/commit/142ac693664bcdf6f6943bbd551017f4d524123f))
* **web:** edit a JSON launch setting in a text area with a check ([#167](https://github.com/bambash/spork/issues/167)) ([e593bf8](https://github.com/bambash/spork/commit/e593bf85de50380de3c96366b04606ae258eea3b))
* **web:** keep the chat draft across a change of page ([#233](https://github.com/bambash/spork/issues/233)) ([e76daaf](https://github.com/bambash/spork/commit/e76daaf9d808c748b266f3d81ff27aa181e2709c)), refs [#228](https://github.com/bambash/spork/issues/228)
* **web:** lead Engines with Basalt and one install action ([#190](https://github.com/bambash/spork/issues/190)) ([dc4cf4f](https://github.com/bambash/spork/commit/dc4cf4f5bccc1bbaa3152023aa24499c65626172)), refs [#171](https://github.com/bambash/spork/issues/171)
* **web:** lead Models with the library and Discover with the download ([#183](https://github.com/bambash/spork/issues/183)) ([04224c9](https://github.com/bambash/spork/commit/04224c965891c4c230ca294abfb988ac96199d70))
* **web:** load a model with one press, with its settings under Advanced ([#176](https://github.com/bambash/spork/issues/176)) ([4360fd0](https://github.com/bambash/spork/commit/4360fd0b4beda370caf9ef58e8a3c8b0db3d6fc3))
* **web:** name the Qwen3.5 and Muse Glimmer recipes and the NVFP4 refusal in Prep ([#175](https://github.com/bambash/spork/issues/175)) ([0b4784f](https://github.com/bambash/spork/commit/0b4784f46bfdcafe1236a66aee0b40f000b58dfb)), refs [#163](https://github.com/bambash/spork/issues/163)
* **web:** offer the upstream and the Unsloth builds of llama.cpp ([#179](https://github.com/bambash/spork/issues/179)) ([0d4fa12](https://github.com/bambash/spork/commit/0d4fa124f755eec67754465692bfb7d56324ba74))
* **web:** open each model of Models in place, and drop the settings dialog ([#164](https://github.com/bambash/spork/issues/164)) ([8d113ac](https://github.com/bambash/spork/commit/8d113acf4ed29eebf2b54562939a3b07e0ae81e9)), refs [#152](https://github.com/bambash/spork/issues/152)
* **web:** open each model of Serve in place, with its launch settings ([#157](https://github.com/bambash/spork/issues/157)) ([e204d78](https://github.com/bambash/spork/commit/e204d7805c5458bca1591abfe5deeabc0d329861))
* **web:** put client address, open findings and found agents first ([#181](https://github.com/bambash/spork/issues/181)) ([d7041e1](https://github.com/bambash/spork/commit/d7041e1a2aba0b2a8c56ae2464ff07663091bdbc))
* **web:** show live machine readings in the header ([#207](https://github.com/bambash/spork/issues/207)) ([c3e78db](https://github.com/bambash/spork/commit/c3e78db3a102ac329f955df3a83ac2b3bc22246e)), refs [#151](https://github.com/bambash/spork/issues/151)
* **web:** show the cause and the next step of a failed load ([#195](https://github.com/bambash/spork/issues/195)) ([5ba0f99](https://github.com/bambash/spork/commit/5ba0f9908b92ab9ef6b4316fdc63d06ab2d4e4ed))
* **web:** show the first steps on Home until an engine and a model are there ([#173](https://github.com/bambash/spork/issues/173)) ([684cda9](https://github.com/bambash/spork/commit/684cda937bbfd9c4bbbd9b33597b3ac72308f736))
* **web:** show the licence of Basalt in its details ([#197](https://github.com/bambash/spork/issues/197)) ([acddc3a](https://github.com/bambash/spork/commit/acddc3a22055721c860c7a41fcf152eab4f1b688)), refs [#51](https://github.com/bambash/spork/issues/51)
* **winsys:** add the calls of a named job object ([#226](https://github.com/bambash/spork/issues/226)) ([c253570](https://github.com/bambash/spork/commit/c2535702bc4bf05edbc4b70eaa8e1f466466f149))


### Fixes

* **api:** ask the fleet for the folders of a path setting ([#178](https://github.com/bambash/spork/issues/178)) ([0692d58](https://github.com/bambash/spork/commit/0692d58f539056977eef48457fa3dbc8dbc55a81)), refs [#44](https://github.com/bambash/spork/issues/44)
* **api:** name the program that holds a port in a refused setting change ([#186](https://github.com/bambash/spork/issues/186)) ([96ad212](https://github.com/bambash/spork/commit/96ad212e9ad40513c8c7043513857802791c08ea)), refs [#108](https://github.com/bambash/spork/issues/108)
* **engines:** install from the repository that the page showed ([#209](https://github.com/bambash/spork/issues/209)) ([3b065ff](https://github.com/bambash/spork/commit/3b065ff49ee3c8a7d8aae34fe88402dc401f8b44)), refs [#49](https://github.com/bambash/spork/issues/49)
* **fit:** count the cache in the expert-cache mode of llama.cpp ([#208](https://github.com/bambash/spork/issues/208)) ([7168682](https://github.com/bambash/spork/commit/71686823d63dbad6527911ae772b29d87f2c4a4c))
* **fleet:** reserve the start of a swap before the old model stops ([#215](https://github.com/bambash/spork/issues/215)) ([f2abda7](https://github.com/bambash/spork/commit/f2abda760c4c92a4eb2d075513c02195b6db8d16))
* **gateway:** name the conversion when a conversion refuses a load ([#218](https://github.com/bambash/spork/issues/218)) ([6d7560a](https://github.com/bambash/spork/commit/6d7560a37a9c7bbd73547f288208e2f65005cf3a)), refs [#146](https://github.com/bambash/spork/issues/146)
* **llamacpp:** set expected start lines aside before classing a failure ([#189](https://github.com/bambash/spork/issues/189)) ([c8ebe6f](https://github.com/bambash/spork/commit/c8ebe6fb376ff1ea0ba5d07cb78f36fde987b712)), refs [#188](https://github.com/bambash/spork/issues/188)
* **prep:** accept a Basalt version that starts with v ([#166](https://github.com/bambash/spork/issues/166)) ([7827ade](https://github.com/bambash/spork/commit/7827ade83b93381f208fce5c949aefb54b5731de)), refs [#165](https://github.com/bambash/spork/issues/165)
* **prep:** count a converter that did not stop as a running conversion ([#212](https://github.com/bambash/spork/issues/212)) ([b2f6a81](https://github.com/bambash/spork/commit/b2f6a81f7ab129998c448d7249ca2e866f33cc2b))
* **web:** keep a working engine closed and without a problem count ([#193](https://github.com/bambash/spork/issues/193)) ([4356ced](https://github.com/bambash/spork/commit/4356ced7bd51c9451b0303616539d5563bd1c570)), refs [#192](https://github.com/bambash/spork/issues/192)
* **web:** keep the chat draft across a model change ([#220](https://github.com/bambash/spork/issues/220)) ([8c96d77](https://github.com/bambash/spork/commit/8c96d7744e0576ed3d2e7b55b4e77a9fb7e52a12))
* **web:** name no cause in the notification of a failed load ([#199](https://github.com/bambash/spork/issues/199)) ([32840ea](https://github.com/bambash/spork/commit/32840ea5954790ed70f0978bece1c696b9924aa5)), refs [#198](https://github.com/bambash/spork/issues/198)
* **web:** parse a chat reply in linear time ([#222](https://github.com/bambash/spork/issues/222)) ([452ec24](https://github.com/bambash/spork/commit/452ec24139fa44a5b31a59a367362ffde708a0ad))
* **web:** parse a streaming reply once per frame and keep closed blocks ([#225](https://github.com/bambash/spork/issues/225)) ([cd0aeb9](https://github.com/bambash/spork/commit/cd0aeb976b9f152cb33fdb904b7d5993e4e06720)), refs [#80](https://github.com/bambash/spork/issues/80)
* **web:** show the text of a conversion that a model load stopped ([#216](https://github.com/bambash/spork/issues/216)) ([b644b63](https://github.com/bambash/spork/commit/b644b639c1f8936ddca7f1172d47c6b8e8e17c96))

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
