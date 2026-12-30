# Changelog

## [0.11.2](https://github.com/bambash/spork/compare/v0.11.1...v0.11.2) (2026-12-30)


### Fixes

* **integrations:** keep the path of a settings folder out of every log line ([#770](https://github.com/bambash/spork/issues/770)) ([d39a716](https://github.com/bambash/spork/commit/d39a716718ea13f5989f48acbfbe96f9f722f167)), refs [#477](https://github.com/bambash/spork/issues/477)
* **usage:** keep paths out of the clear and prune errors, and name what a clear emptied ([#768](https://github.com/bambash/spork/issues/768)) ([beb6776](https://github.com/bambash/spork/commit/beb6776ed3dfa2bc60ec3c083f95fa4fd6e8d693)), refs [#485](https://github.com/bambash/spork/issues/485)
* **web:** keep the Bench page as wide as the window, and tell two runs apart in Side by side ([#769](https://github.com/bambash/spork/issues/769)) ([ca201b6](https://github.com/bambash/spork/commit/ca201b6dc22383e4acd56227bf008cf2c25dc8b3)), refs [#492](https://github.com/bambash/spork/issues/492)
* **web:** move the view for a link to the engine that the address names ([#767](https://github.com/bambash/spork/issues/767)) ([c819cc0](https://github.com/bambash/spork/commit/c819cc0449b4a095359dedbfed849f54ab123a0b)), refs [#479](https://github.com/bambash/spork/issues/479)

## [0.11.1](https://github.com/bambash/spork/compare/v0.11.0...v0.11.1) (2026-12-25)


### Fixes

* **catalog:** remove the known failure of Mistral 5 Nano on a GPU with memory of its own ([#763](https://github.com/bambash/spork/issues/763)) ([1698843](https://github.com/bambash/spork/commit/16988430e642bb88765e01f1514a83bd599e905b)), refs [#761](https://github.com/bambash/spork/issues/761)
* **hub:** accept a Hugging Face token longer than 512 characters ([#760](https://github.com/bambash/spork/issues/760)) ([d4d5b67](https://github.com/bambash/spork/commit/d4d5b67d0c89a4b9cd1da57c22f616e69519a83d)), refs [#758](https://github.com/bambash/spork/issues/758)

## [0.11.0](https://github.com/bambash/spork/compare/v0.10.0...v0.11.0) (2026-12-25)


### Features

* **cli:** show the usage by key for any span ([#757](https://github.com/bambash/spork/issues/757)) ([e90fb4d](https://github.com/bambash/spork/commit/e90fb4d17e6f946bacb3506551d2eb03a1b56ff0)), refs [#732](https://github.com/bambash/spork/issues/732)
* **fit:** use the size that the engine loads, not the size of the file ([#746](https://github.com/bambash/spork/issues/746)) ([773403c](https://github.com/bambash/spork/commit/773403c6f440fb96ca50e83534890e2d474f86d3))
* **gateway:** list the known failures of a model on this machine ([#753](https://github.com/bambash/spork/issues/753)) ([e71e4f7](https://github.com/bambash/spork/commit/e71e4f73d0223188cd632abc409e8b4b6d5c69bb))
* **usage:** keep the ID of the key in the request log ([#751](https://github.com/bambash/spork/issues/751)) ([f88995f](https://github.com/bambash/spork/commit/f88995fbfeb844b69327a87ad2795931887bc67b))
* **usage:** save the usage of each key in the history ([#756](https://github.com/bambash/spork/issues/756)) ([c40e716](https://github.com/bambash/spork/commit/c40e71608da0b27c3151afc9337deabba1bdbc11))
* **web:** show the GPU memory that the loaded model holds ([#744](https://github.com/bambash/spork/issues/744)) ([cd7cfd1](https://github.com/bambash/spork/commit/cd7cfd1411eae68be83491567b085aefb24dd7ff))


### Fixes

* **fit:** use the measured conversation cache of a Basalt pack ([#755](https://github.com/bambash/spork/issues/755)) ([425f7f3](https://github.com/bambash/spork/commit/425f7f3160a77928f45c65e0d94d7d3a9d44371a)), refs [#749](https://github.com/bambash/spork/issues/749)
* **fleet:** keep the loaded model when the requested one has a known failure ([#754](https://github.com/bambash/spork/issues/754)) ([3bf5fd3](https://github.com/bambash/spork/commit/3bf5fd3da2d080ceb4bb68370c898a76b9327804)), refs [#557](https://github.com/bambash/spork/issues/557)

## [0.10.0](https://github.com/bambash/spork/compare/v0.9.0...v0.10.0) (2026-12-24)


### Features

* **cli:** follow the model list live with spork ps --watch ([#742](https://github.com/bambash/spork/issues/742)) ([d2f6de4](https://github.com/bambash/spork/commit/d2f6de4f029dfbc76a312ea71e13926c155cb6a6)), refs [#611](https://github.com/bambash/spork/issues/611)
* **cli:** list, read, and dismiss notifications from the terminal ([#741](https://github.com/bambash/spork/issues/741)) ([8af619a](https://github.com/bambash/spork/commit/8af619aa82bb7eadc1518ab0ab019b35638346f5))
* **cli:** print requests and tokens by model and key ([#730](https://github.com/bambash/spork/issues/730)) ([877659a](https://github.com/bambash/spork/commit/877659a468c353991a6694a4b864a40db71330a7)), refs [#610](https://github.com/bambash/spork/issues/610)
* **cli:** run a benchmark from the terminal ([#740](https://github.com/bambash/spork/issues/740)) ([d7ca991](https://github.com/bambash/spork/commit/d7ca991679ed006a5573a762adc5c756003eb896)), refs [#608](https://github.com/bambash/spork/issues/608)
* **cli:** show the machine and the loaded model live in the terminal ([#736](https://github.com/bambash/spork/issues/736)) ([2c8f704](https://github.com/bambash/spork/commit/2c8f7040d12076e95e653b8973abda969f7aebf9)), refs [#609](https://github.com/bambash/spork/issues/609)


### Fixes

* **bench:** show the age of kept GPU facts in the device report ([#724](https://github.com/bambash/spork/issues/724)) ([3a69402](https://github.com/bambash/spork/commit/3a6940212de401c341648d59ba392868ebac4b52)), refs [#715](https://github.com/bambash/spork/issues/715)
* **bench:** withhold more variables, home folders, and keys in the device report ([#728](https://github.com/bambash/spork/issues/728)) ([62d0d88](https://github.com/bambash/spork/commit/62d0d888a9b85dbe99889582161283c614f2fd21)), refs [#535](https://github.com/bambash/spork/issues/535)
* **fleet:** update the failure message when a later unload fails ([#726](https://github.com/bambash/spork/issues/726)) ([0da61e9](https://github.com/bambash/spork/commit/0da61e908b05cb2ae181dd0c8d9d170dc6c1fe63)), refs [#543](https://github.com/bambash/spork/issues/543)
* **gateway:** take the first token from the first chunk that holds content ([#731](https://github.com/bambash/spork/issues/731)) ([865949e](https://github.com/bambash/spork/commit/865949e76b0d55abd1243a091b4cea9bd911ea45))
* **web:** read the fit labels again after an engine change ([#727](https://github.com/bambash/spork/issues/727)) ([5b44f00](https://github.com/bambash/spork/commit/5b44f0060d2cd39b2c5de46e309e5cc0c79f7bcb)), refs [#437](https://github.com/bambash/spork/issues/437)

## [0.9.0](https://github.com/bambash/spork/compare/v0.8.2...v0.9.0) (2026-12-24)


### Features

* **cli:** list, show, and delete the recipes of a model ([#718](https://github.com/bambash/spork/issues/718)) ([32116e4](https://github.com/bambash/spork/commit/32116e4ef9d6c2b2326fe96e6b56a3eb53a66a4b))
* **cli:** load a model with a recipe ([#714](https://github.com/bambash/spork/issues/714)) ([13cb17d](https://github.com/bambash/spork/commit/13cb17d28575757ced46422feef204d58147fd2f))
* **cli:** save a recipe from the terminal ([#719](https://github.com/bambash/spork/issues/719)) ([e4d5f61](https://github.com/bambash/spork/commit/e4d5f61fc57f9846a687d24284447fe0fb7e7390)), refs [#606](https://github.com/bambash/spork/issues/606)


### Fixes

* **api:** describe a field that can be left out as not null ([#717](https://github.com/bambash/spork/issues/717)) ([edc2576](https://github.com/bambash/spork/commit/edc2576c2dd6df63226646de635b8e74c9e25518)), refs [#655](https://github.com/bambash/spork/issues/655)
* **api:** drop an error code that two settings routes never answer ([#713](https://github.com/bambash/spork/issues/713)) ([9498161](https://github.com/bambash/spork/commit/9498161d9f37be9f1b008e38f38dcd795dad1102))
* **bench:** leave out a driver version from an earlier read ([#711](https://github.com/bambash/spork/issues/711)) ([662e772](https://github.com/bambash/spork/commit/662e772f8505ec88478f0bde2e3e4dfa0a2d13a9)), refs [#699](https://github.com/bambash/spork/issues/699)

## [0.8.2](https://github.com/bambash/spork/compare/v0.8.1...v0.8.2) (2026-12-24)


### Fixes

* **fleet:** try a load on demand again 5 minutes after memory ran out ([#708](https://github.com/bambash/spork/issues/708)) ([c446002](https://github.com/bambash/spork/commit/c4460026febf95337e4cd8a56b687acfc6ca3a71)), refs [#697](https://github.com/bambash/spork/issues/697)
* **gateway:** end a failed /v1/responses stream with an error event ([#710](https://github.com/bambash/spork/issues/710)) ([17866ea](https://github.com/bambash/spork/commit/17866eafb23849977ae93b4e83ee781002b26da4)), refs [#696](https://github.com/bambash/spork/issues/696)

## [0.8.1](https://github.com/bambash/spork/compare/v0.8.0...v0.8.1) (2026-12-24)


### Fixes

* **cli:** accept the served name and the short name of a model ([#705](https://github.com/bambash/spork/issues/705)) ([f3c3ea9](https://github.com/bambash/spork/commit/f3c3ea9d1eb8176cb5c09b5e2e6b017e33d3bb03))
* **cli:** take every model name in launch, models rm and completion ([#707](https://github.com/bambash/spork/issues/707)) ([000932d](https://github.com/bambash/spork/commit/000932d04b9cc546a5262b740a8d51db24ad6ee6)), refs [#698](https://github.com/bambash/spork/issues/698)

## [0.8.0](https://github.com/bambash/spork/compare/v0.7.0...v0.8.0) (2026-12-24)


### Features

* **api:** describe the control API with OpenAPI ([#623](https://github.com/bambash/spork/issues/623)) ([4dbacc9](https://github.com/bambash/spork/commit/4dbacc9e38a87dbb76cf575744511ee9962dd6d6))
* **api:** describe the engine, Hub and preparation routes ([#646](https://github.com/bambash/spork/issues/646)) ([d592bd7](https://github.com/bambash/spork/commit/d592bd7575b79480d202bb0cbf403573b4922e69))
* **api:** describe the model and fleet routes ([#637](https://github.com/bambash/spork/issues/637)) ([720c84c](https://github.com/bambash/spork/commit/720c84caff9581d26d4b1405547121a566088c6d))
* **api:** describe the remaining routes ([#650](https://github.com/bambash/spork/issues/650)) ([3038986](https://github.com/bambash/spork/commit/3038986afb2980ea52366eb9bf342648a20f8e08))
* **api:** describe the settings and sign-in routes ([#630](https://github.com/bambash/spork/issues/630)) ([89794a1](https://github.com/bambash/spork/commit/89794a113d1e7a487fa15521aad0920cd0301a41))
* **api:** refuse a route without a description ([#653](https://github.com/bambash/spork/issues/653)) ([610a988](https://github.com/bambash/spork/commit/610a988818a65146b8c671ae4ad4d4faa9ae8766)), refs [#602](https://github.com/bambash/spork/issues/602)
* **cli:** add spork pull, spork downloads and spork models list ([#647](https://github.com/bambash/spork/issues/647)) ([17f0f37](https://github.com/bambash/spork/commit/17f0f371eb270c9ab1db1925adc6cfde7c9b7f51)), refs [#604](https://github.com/bambash/spork/issues/604)
* **cli:** add the spork engines commands ([#663](https://github.com/bambash/spork/issues/663)) ([d5f2264](https://github.com/bambash/spork/commit/d5f2264857c1a0013e862bb40f77916e23968833)), refs [#605](https://github.com/bambash/spork/issues/605)
* **cli:** download a model with spork pull ([#639](https://github.com/bambash/spork/issues/639)) ([bd44fd6](https://github.com/bambash/spork/commit/bd44fd6419e9d0e40b1fc7ac19806c0f4960e433))
* **cli:** install an engine and cancel an install ([#649](https://github.com/bambash/spork/issues/649)) ([b0a3095](https://github.com/bambash/spork/commit/b0a30952f1e11b45ba77d412ed6005b65a3a3f54))
* **cli:** list and steer the downloads ([#625](https://github.com/bambash/spork/issues/625)) ([038fba1](https://github.com/bambash/spork/commit/038fba1f758b4db9ab41710b65bb2aa385937cec))
* **cli:** list the engines and their copies ([#627](https://github.com/bambash/spork/issues/627)) ([ae361ae](https://github.com/bambash/spork/commit/ae361ae91a7c38d94b7d94ac7ddd1a2f3adf1314))
* **cli:** list the installed models ([#624](https://github.com/bambash/spork/issues/624)) ([8ab7967](https://github.com/bambash/spork/commit/8ab7967b8caa686e377134872718f9aabc68ed7d))
* **cli:** say whether a model fits before a load ([#628](https://github.com/bambash/spork/issues/628)) ([ddf3c51](https://github.com/bambash/spork/commit/ddf3c51b5b8ef8ebd7834e746c40ade10053ec51)), refs [#607](https://github.com/bambash/spork/issues/607)
* **cli:** set, check and remove an engine copy ([#638](https://github.com/bambash/spork/issues/638)) ([59f70ae](https://github.com/bambash/spork/commit/59f70ae99eaa18af357b5a988b38c632a99c55a7))
* **cli:** update an engine and make it the default ([#654](https://github.com/bambash/spork/issues/654)) ([020b993](https://github.com/bambash/spork/commit/020b9935a7c1b12b4c700d14f393b5ee946adb6b))
* **fleet:** state the served name and the short name in the model list ([#701](https://github.com/bambash/spork/issues/701)) ([2ad37d2](https://github.com/bambash/spork/commit/2ad37d2bb7b3eee89b2c1bd1ab5d4166cbe7e28e))
* **models:** open Prep from the notification of a failed conversion ([#665](https://github.com/bambash/spork/issues/665)) ([161aa21](https://github.com/bambash/spork/commit/161aa216109749e0845d76286cddb309c0c758fd))
* **notify:** raise a notification when a conversion ends ([#664](https://github.com/bambash/spork/issues/664)) ([9f3d85b](https://github.com/bambash/spork/commit/9f3d85b049846c1d5a3950a53d8df3f5e6966391))
* **prep:** convert with Basalt 0.11.0 ([#687](https://github.com/bambash/spork/issues/687)) ([6766a3a](https://github.com/bambash/spork/commit/6766a3aee493296ab7352a77a430dac420cd2444)), refs [#677](https://github.com/bambash/spork/issues/677)
* **prep:** notify when Spork stopped during a conversion ([#675](https://github.com/bambash/spork/issues/675)) ([69f4a74](https://github.com/bambash/spork/commit/69f4a749e13288f937ea406520069f6a0fc14de8)), refs [#645](https://github.com/bambash/spork/issues/645)
* **prep:** refuse a checkpoint whose draft head the converter does not use ([#657](https://github.com/bambash/spork/issues/657)) ([7c36f83](https://github.com/bambash/spork/commit/7c36f831f7d7702d3c059e3f7c0caa8d2fd2acdc)), refs [#643](https://github.com/bambash/spork/issues/643)
* **prep:** refuse a checkpoint whose vision settings the converter does not take ([#682](https://github.com/bambash/spork/issues/682)) ([d7f17f3](https://github.com/bambash/spork/commit/d7f17f390b8ebe025cb8f917aa5b45cb4d83a4d6))
* **prep:** refuse a checkpoint whose vision tensors the converter cannot read ([#684](https://github.com/bambash/spork/issues/684)) ([ca2f13e](https://github.com/bambash/spork/commit/ca2f13ea067a338dbdfd76ecd10d7bb2ca86f8e7)), refs [#661](https://github.com/bambash/spork/issues/661)
* **prep:** refuse a vision checkpoint without its preprocessor file ([#652](https://github.com/bambash/spork/issues/652)) ([6a28621](https://github.com/bambash/spork/commit/6a286210cf0d899c7c21892cb27202506761637e))
* **prep:** say why no recipe is offered and what to do ([#686](https://github.com/bambash/spork/issues/686)) ([4671cfe](https://github.com/bambash/spork/commit/4671cfe18ca8b9a0bae7fe50103eb4c8434a24c9))
* **usage:** show the code of a failed request in the request log ([#702](https://github.com/bambash/spork/issues/702)) ([e005f10](https://github.com/bambash/spork/commit/e005f101aa5ff08f4507b2b168d416f5dd59ec02)), refs [#585](https://github.com/bambash/spork/issues/585)


### Fixes

* **advisor:** name a Basalt load that ends because RAM ran out ([#690](https://github.com/bambash/spork/issues/690)) ([6e67b44](https://github.com/bambash/spork/commit/6e67b447f82699aa10c83895c599541932c30a2d))
* **api:** answer 409 when an install blocks the removal of an engine copy ([#656](https://github.com/bambash/spork/issues/656)) ([9778060](https://github.com/bambash/spork/commit/977806078e7a17194a625a8c1d53f87d3b44ef6c)), refs [#633](https://github.com/bambash/spork/issues/633)
* **api:** log a request that the client ended as ended, not as a failure ([#680](https://github.com/bambash/spork/issues/680)) ([48ecac4](https://github.com/bambash/spork/commit/48ecac48f30b72c1ba9dbd15ccdde7e3d025a3ab))
* **cli:** end a fit of an unsupported model with 6, and complete the versions of an install ([#670](https://github.com/bambash/spork/issues/670)) ([11aa8e3](https://github.com/bambash/spork/commit/11aa8e3c14fd3b01e66ee548ff860cb9b360c4ca))
* **cli:** give the two test helpers of the lists different names ([#641](https://github.com/bambash/spork/issues/641)) ([570c0d0](https://github.com/bambash/spork/commit/570c0d0c92fc43a33bd73dd30eb37e8e289174f1)), refs [#640](https://github.com/bambash/spork/issues/640)
* **cli:** keep raw control characters and setup paths out of the output ([#671](https://github.com/bambash/spork/issues/671)) ([29e67bc](https://github.com/bambash/spork/commit/29e67bc7cf0cbc198890babe1fce1faf273f959c))
* **cli:** use one text for a call that runs out of time ([#676](https://github.com/bambash/spork/issues/676)) ([8fa8454](https://github.com/bambash/spork/commit/8fa84546a413e1b4a4587b603bdd59590e40f992)), refs [#635](https://github.com/bambash/spork/issues/635)
* **daemon:** finish the scan of the model folders when the client leaves ([#683](https://github.com/bambash/spork/issues/683)) ([6e1af0a](https://github.com/bambash/spork/commit/6e1af0a8511fecba46247dd1a8d0d75f057191c0))
* **daemon:** finish the search for an engine copy when the client leaves ([#685](https://github.com/bambash/spork/issues/685)) ([fa5111f](https://github.com/bambash/spork/commit/fa5111f42c1644b5bcf7be5b7953ff0676a1425b))
* **doctor:** show the age of kept GPU facts ([#694](https://github.com/bambash/spork/issues/694)) ([df70892](https://github.com/bambash/spork/commit/df70892c000f1f8a41bb62b5a114ea7c8a5077d1))
* **doctor:** show the age of kept GPU facts on the engine checks ([#700](https://github.com/bambash/spork/issues/700)) ([65b0230](https://github.com/bambash/spork/commit/65b02305354a893f3075f9abc9eacea0763c4e87)), refs [#560](https://github.com/bambash/spork/issues/560)
* **engines:** keep the options of a vLLM copy across a restart ([#688](https://github.com/bambash/spork/issues/688)) ([e423eca](https://github.com/bambash/spork/commit/e423eca859268f8a1bb563d2eaa417baf8ce6c11))
* **engines:** mark the default in the check of a copy by the rule of the list ([#674](https://github.com/bambash/spork/issues/674)) ([80c814a](https://github.com/bambash/spork/commit/80c814a6f3f97423d88cba9320f20dbbe492af5c)), refs [#667](https://github.com/bambash/spork/issues/667)
* **engines:** remove a default engine copy that cannot run ([#666](https://github.com/bambash/spork/issues/666)) ([ee99ab8](https://github.com/bambash/spork/commit/ee99ab8f94704b1dba46825d223a38435ef85d4b)), refs [#642](https://github.com/bambash/spork/issues/642)
* **gateway:** record a stream that the engine failed in as failed ([#689](https://github.com/bambash/spork/issues/689)) ([1761a33](https://github.com/bambash/spork/commit/1761a33abdb5c35e13e372708630fc66d2866036))
* **gateway:** record an engine failure on /v1/responses ([#692](https://github.com/bambash/spork/issues/692)) ([a6d2946](https://github.com/bambash/spork/commit/a6d29468dac335545b5789bef4621ffac0a88052))
* **integrations:** never write a settings key a second time ([#669](https://github.com/bambash/spork/issues/669)) ([75a21e7](https://github.com/bambash/spork/commit/75a21e7807eedc33f084c1b5ded4f6fabab547cf)), refs [#662](https://github.com/bambash/spork/issues/662)
* **integrations:** show no value of the settings file in a preview ([#659](https://github.com/bambash/spork/issues/659)) ([4a96e21](https://github.com/bambash/spork/commit/4a96e21b67244e9409c681fb87df5b75d29ffd75)), refs [#651](https://github.com/bambash/spork/issues/651)
* **machine:** keep the GPU of the last answer when nvidia-smi is late ([#691](https://github.com/bambash/spork/issues/691)) ([d89b782](https://github.com/bambash/spork/commit/d89b7828edff88d412fa47df627e82421de9c6d1))
* **models:** keep the focus and the notices of a recipe where the person acts ([#679](https://github.com/bambash/spork/issues/679)) ([7b2f708](https://github.com/bambash/spork/commit/7b2f70831e65b777260b4b2a35a668e613b34ad5)), refs [#636](https://github.com/bambash/spork/issues/636)
* **prep:** keep the reason of a failed conversion ([#648](https://github.com/bambash/spork/issues/648)) ([e7d87e2](https://github.com/bambash/spork/commit/e7d87e2497ada588d11c72029e92a0c4e39a5554))
* **telemetry:** keep the GPU memory size while nvidia-smi is silent ([#693](https://github.com/bambash/spork/issues/693)) ([a06e9ad](https://github.com/bambash/spork/commit/a06e9ad38daab00913895b0d1e3a63046a453473))

## [0.7.0](https://github.com/bambash/spork/compare/v0.6.0...v0.7.0) (2026-12-24)


### Features

* **basalt:** find cuBLAS in a folder that Spork sets ([#582](https://github.com/bambash/spork/issues/582)) ([4f2d3de](https://github.com/bambash/spork/commit/4f2d3de5a200553e5f977849a249868162b0ddfa))
* **chat:** offer Load again after a load that failed ([#555](https://github.com/bambash/spork/issues/555)) ([af692fb](https://github.com/bambash/spork/commit/af692fb810c875f595121945bfc5cfe62bba1210)), refs [#470](https://github.com/bambash/spork/issues/470)
* **cli:** read the fit of the models and hold its words ([#621](https://github.com/bambash/spork/issues/621)) ([7949d52](https://github.com/bambash/spork/commit/7949d527aceef0992febb5cbf48ffd3930bf8156))
* **doctor:** check what Basalt needs on an RTX Spark under WSL2 ([#596](https://github.com/bambash/spork/issues/596)) ([e324b14](https://github.com/bambash/spork/commit/e324b14af4aabfdcd0f6f3a1c168e7afb0463bf3))
* **doctor:** say what the RAM of WSL2 means for a load ([#616](https://github.com/bambash/spork/issues/616)) ([650755c](https://github.com/bambash/spork/commit/650755cda257cee0194e1b79c0c02448cef1b649))
* **doctor:** say which cuBLAS Basalt uses on Linux ([#600](https://github.com/bambash/spork/issues/600)) ([1e79d2c](https://github.com/bambash/spork/commit/1e79d2cef177fd9c38863373ef192684d326d4f7))
* **doctor:** warn about a model folder on a Windows drive under WSL2 ([#598](https://github.com/bambash/spork/issues/598)) ([eb1132b](https://github.com/bambash/spork/commit/eb1132bef9001bfbb3001515d39cac5ad4fc0a32))
* **enginemgr:** download cuBLAS on Linux when the system has none ([#595](https://github.com/bambash/spork/issues/595)) ([1b805cb](https://github.com/bambash/spork/commit/1b805cba138e543bd33ef6c35ae732483971e79a))
* **enginemgr:** install Basalt on Linux on Arm64 ([#579](https://github.com/bambash/spork/issues/579)) ([df4cc76](https://github.com/bambash/spork/commit/df4cc765bef3b33caa1451938c4de4497605a7ec))
* **engine:** read the signs of an engine that failed inside a request ([#556](https://github.com/bambash/spork/issues/556)) ([8198d22](https://github.com/bambash/spork/commit/8198d22a65c7b76a34024e47bff0cf0df5dc7816))
* **fake:** let a demo model think, so that the demo shows the Thinking switch ([#563](https://github.com/bambash/spork/issues/563)) ([c28b2aa](https://github.com/bambash/spork/commit/c28b2aa0c05a4258515b0f98788ab300e5f29eea))
* **fit:** say how long a conversation fits beside the model ([#571](https://github.com/bambash/spork/issues/571)) ([7683ec4](https://github.com/bambash/spork/commit/7683ec49ce792853c7955fd39ce9257867b352eb))
* **fleet:** put the engine version on the instance ([#552](https://github.com/bambash/spork/issues/552)) ([137e329](https://github.com/bambash/spork/commit/137e32987fd9b8e180d1a184c84ad9fd50052bcf))
* **fleet:** record an engine that fails inside a request ([#572](https://github.com/bambash/spork/issues/572)) ([61d50ed](https://github.com/bambash/spork/commit/61d50edcc93691602309701aa7abc756e1a41e98))
* **fleet:** report the memory that a loaded model holds ([#564](https://github.com/bambash/spork/issues/564)) ([cb8f6e3](https://github.com/bambash/spork/commit/cb8f6e34b7df3eac9b3c2454d7b16b72af851df2))
* **fleet:** save named launch settings for a model ([#561](https://github.com/bambash/spork/issues/561)) ([3ad4af7](https://github.com/bambash/spork/commit/3ad4af7ea8b4d66626629e30d37f6aa238ccf5be))
* **fleet:** start a model with a recipe ([#588](https://github.com/bambash/spork/issues/588)) ([46c3fea](https://github.com/bambash/spork/commit/46c3fea54fd5a0349bbf7db1f9e1e660317f46fe))
* **gateway:** choose a recipe in the model field ([#601](https://github.com/bambash/spork/issues/601)) ([a42a82b](https://github.com/bambash/spork/commit/a42a82b78ab3f2a821a92c08441168b65976d993))
* **gateway:** give an engine failure a stable error code ([#581](https://github.com/bambash/spork/issues/581)) ([f6de028](https://github.com/bambash/spork/commit/f6de028c61da56f919d864ab609198d851e8a888))
* **library:** name the model files that the list leaves out ([#592](https://github.com/bambash/spork/issues/592)) ([6dd5866](https://github.com/bambash/spork/commit/6dd58664b9512a569a433a297a3297d14e5b42a4))
* **machine:** name the processor of an Arm64 Linux ([#594](https://github.com/bambash/spork/issues/594)) ([a2947ff](https://github.com/bambash/spork/commit/a2947ffe16f8e741c5d826f51c18cebe0d534d91))
* **machine:** recognize an RTX Spark under WSL2 ([#584](https://github.com/bambash/spork/issues/584)) ([2f633c7](https://github.com/bambash/spork/commit/2f633c7bdf6796361a2f0c6f37c521c9ed55689b))
* **models:** save and load recipes in the workbench ([#619](https://github.com/bambash/spork/issues/619)) ([212fca4](https://github.com/bambash/spork/commit/212fca492bba6d87cb60a78075f5a7b0c9e46659)), refs [#440](https://github.com/bambash/spork/issues/440)
* **models:** show a loaded model whose engine failed ([#599](https://github.com/bambash/spork/issues/599)) ([87f1736](https://github.com/bambash/spork/commit/87f1736df40094efe1f4249ba3690d8398df77cf)), refs [#516](https://github.com/bambash/spork/issues/516)
* **models:** show the notes of the library on the Models page ([#612](https://github.com/bambash/spork/issues/612)) ([b60e828](https://github.com/bambash/spork/commit/b60e828fef3c3e18a120660b1bd519b663a84ae9))
* **release:** build a program for Linux on Arm64 ([#580](https://github.com/bambash/spork/issues/580)) ([01b0b05](https://github.com/bambash/spork/commit/01b0b055d05bbafaf1eeb1b9334ffc7fd594f511))
* **winsys:** read the GPU memory and the RAM of a process ([#551](https://github.com/bambash/spork/issues/551)) ([c970f2a](https://github.com/bambash/spork/commit/c970f2a21f000b64bd8eb85cfb24ce8636e55557))
* **winsys:** read the memory limit of the control group ([#589](https://github.com/bambash/spork/issues/589)) ([f8bc32b](https://github.com/bambash/spork/commit/f8bc32b147bce196d547dc7f111ee3af9c8aa2f9))


### Fixes

* **chat:** keep the settings and the model of a new conversation across a page visit ([#562](https://github.com/bambash/spork/issues/562)) ([9d299af](https://github.com/bambash/spork/commit/9d299af0cb67039d487f175cee902f353557b9d0)), refs [#330](https://github.com/bambash/spork/issues/330)
* **cli:** wait for the daemon that won when two starts race ([#550](https://github.com/bambash/spork/issues/550)) ([857ea5f](https://github.com/bambash/spork/commit/857ea5f5f35537c0e5402d1291dacdcd9a8f95b6)), refs [#478](https://github.com/bambash/spork/issues/478)
* **daemon:** leave out a model file that a program still writes ([#583](https://github.com/bambash/spork/issues/583)) ([75249c1](https://github.com/bambash/spork/commit/75249c1914aa1f0d74144b159e5ce2c3b189ce97))
* **engines:** accept the version answer of Basalt 0.11.0 ([#620](https://github.com/bambash/spork/issues/620)) ([7d2c9bb](https://github.com/bambash/spork/commit/7d2c9bb8c7e2bfd2cb9275392c3c8782a5b54d9f)), refs [#618](https://github.com/bambash/spork/issues/618)
* **fake:** let the demo engine report how much of the prompt it has read ([#548](https://github.com/bambash/spork/issues/548)) ([54b1275](https://github.com/bambash/spork/commit/54b12757ea8c43fcf2d20be1428a9f030a2ddc9a))
* **fit:** count the cache that a load takes, not the cache of a full conversation ([#554](https://github.com/bambash/spork/issues/554)) ([a3329eb](https://github.com/bambash/spork/commit/a3329eb9a5feea79af6f049893d02fe824f6966e))
* **fleet:** use a copy that another request has just found ([#615](https://github.com/bambash/spork/issues/615)) ([e0b7a67](https://github.com/bambash/spork/commit/e0b7a67297c384b98dd615ba0328de701a322527))
* **web:** keep the focus and the reason of a failed load in view on the Models page ([#565](https://github.com/bambash/spork/issues/565)) ([017084b](https://github.com/bambash/spork/commit/017084b15f324bdb4f1a6fbf2e42f2e39a18ffb4)), refs [#334](https://github.com/bambash/spork/issues/334)
* **web:** keep the focus on the button of a download ([#549](https://github.com/bambash/spork/issues/549)) ([5df46b6](https://github.com/bambash/spork/commit/5df46b6347d8438af5d3c0c6f45ed39a487bd3b8))
* **web:** show one popup for a model that did not load ([#547](https://github.com/bambash/spork/issues/547)) ([a4ffa70](https://github.com/bambash/spork/commit/a4ffa70aaeb19c51f2eb6681c2b882731392c6b3))

## [0.6.0](https://github.com/bambash/spork/compare/v0.5.0...v0.6.0) (2026-12-23)


### Features

* **catalog:** add the measured speeds of two more packs on a 16 GB GPU ([#528](https://github.com/bambash/spork/issues/528)) ([ce0e32b](https://github.com/bambash/spork/commit/ce0e32b84fa5d90b81dd8e080e0b78d132ab05f2))
* **catalog:** record a known failure of a pack on one kind of GPU ([#523](https://github.com/bambash/spork/issues/523)) ([1657329](https://github.com/bambash/spork/commit/1657329fc82a1e5ae80800acbe7091dda14a48e3))
* **fit:** say when a pack reads part of its weights from the disk ([#540](https://github.com/bambash/spork/issues/540)) ([7d7bd6d](https://github.com/bambash/spork/commit/7d7bd6d6b869fc40b82f415ef7bca91890787fd2))
* **release:** build a program for Linux x86-64 ([#520](https://github.com/bambash/spork/issues/520)) ([c9c20b5](https://github.com/bambash/spork/commit/c9c20b597f69295374102c91fe572ffffabdb642))
* **web:** offer Unload while an unload is not confirmed ([#518](https://github.com/bambash/spork/issues/518)) ([00975c7](https://github.com/bambash/spork/commit/00975c7c7fca19d860609f906fe8d1421ce9cbbd)), refs [#435](https://github.com/bambash/spork/issues/435)
* **web:** put the picks that run well first in setup ([#541](https://github.com/bambash/spork/issues/541)) ([36ba64b](https://github.com/bambash/spork/commit/36ba64b025521e2853bc2217a8a03a5b3ac0f4c2)), refs [#517](https://github.com/bambash/spork/issues/517)


### Fixes

* **advisor:** say that the weights fill the GPU memory ([#522](https://github.com/bambash/spork/issues/522)) ([9cb9b90](https://github.com/bambash/spork/commit/9cb9b90d10f0a7d07f5e8e2b71e5926c6a9705f9))
* **bench:** withhold keys and shell variables in the device report ([#526](https://github.com/bambash/spork/issues/526)) ([ec6ea57](https://github.com/bambash/spork/commit/ec6ea577656e0cbef4c9c4739474e6afd64258df))
* **chat:** keep the message box while the models are read after a failed load ([#546](https://github.com/bambash/spork/issues/546)) ([48cee23](https://github.com/bambash/spork/commit/48cee23773117fcf01932fc0b4ca1279c5857f13))
* **doctor:** give advice that is true where Spork does not install the engine ([#530](https://github.com/bambash/spork/issues/530)) ([73b4da4](https://github.com/bambash/spork/commit/73b4da4671c9ad71098bf1aebf6057310efa6165)), refs [#502](https://github.com/bambash/spork/issues/502)
* **fleet:** check the fit before a load on demand unloads the loaded model ([#525](https://github.com/bambash/spork/issues/525)) ([085d264](https://github.com/bambash/spork/commit/085d264314ebbe4317e285a98b5da0c2985dd3fc)), refs [#508](https://github.com/bambash/spork/issues/508)
* **fleet:** keep the fit labels after a restart of the daemon ([#531](https://github.com/bambash/spork/issues/531)) ([506da7a](https://github.com/bambash/spork/commit/506da7aa1bf6c137d924e900b07a93fa02dc40e0))
* **fleet:** say what is true when an unload is not confirmed ([#542](https://github.com/bambash/spork/issues/542)) ([8a1a966](https://github.com/bambash/spork/commit/8a1a9661bbc6dcd76201bcc184dfabfa96d382ff)), refs [#515](https://github.com/bambash/spork/issues/515)
* **web:** close a popup with one Escape on its Close button ([#545](https://github.com/bambash/spork/issues/545)) ([5b5c3c7](https://github.com/bambash/spork/commit/5b5c3c7f81f99196436f432692654856f9796056))
* **web:** make the notice of an unconfirmed unload quieter ([#533](https://github.com/bambash/spork/issues/533)) ([6d2bcc1](https://github.com/bambash/spork/commit/6d2bcc1d564f2ac57299b2a1c0ea9dad755d1eba)), refs [#514](https://github.com/bambash/spork/issues/514)
* **web:** show the GPU size as sold and only the speed of this kind of machine ([#527](https://github.com/bambash/spork/issues/527)) ([d1c676b](https://github.com/bambash/spork/commit/d1c676b16292ed50cd436e5927362ada23d97b95))
* **web:** steady the Engines tab and explain the addresses of the workbench ([#532](https://github.com/bambash/spork/issues/532)) ([2f3f3cc](https://github.com/bambash/spork/commit/2f3f3cc4d6ae1223bc82d42f989ebdbb95c681b2))

## [0.5.0](https://github.com/bambash/spork/compare/v0.4.0...v0.5.0) (2026-12-23)


### Features

* **api:** bind a workbench session to the run of the daemon ([#346](https://github.com/bambash/spork/issues/346)) ([b9d7af6](https://github.com/bambash/spork/commit/b9d7af61a19739dcda40cb88f34219efbe9ab976)), refs [#42](https://github.com/bambash/spork/issues/42)
* **basalt:** offer idle sleep on Linux ([#499](https://github.com/bambash/spork/issues/499)) ([47105e7](https://github.com/bambash/spork/commit/47105e7e16eedf7667777be02b9efd484e6046a3))
* **basalt:** support Linux AMD64 on WSL2 ([#263](https://github.com/bambash/spork/issues/263)) ([77f3dcd](https://github.com/bambash/spork/commit/77f3dcd7caf7e1dfb868f92756f1ebf5ca698bee)), refs [#153](https://github.com/bambash/spork/issues/153)
* **bench:** make the device report fit any RTX Blackwell machine ([#507](https://github.com/bambash/spork/issues/507)) ([4191d04](https://github.com/bambash/spork/commit/4191d048dfeb27c9f836cd017ad828f3f72b049d))
* **bench:** record the system, the RAM and the kind of memory of a run ([#486](https://github.com/bambash/spork/issues/486)) ([9c729ce](https://github.com/bambash/spork/commit/9c729ce3a917a44ad84848ee72f622fb0b811b1a))
* **catalog:** add the measured speed on a 16 GB GPU ([#512](https://github.com/bambash/spork/issues/512)) ([7d1fc4d](https://github.com/bambash/spork/commit/7d1fc4d69d43abae4bd46f60d11aa85d5723d1bf))
* **chat:** choose any model and load it on send ([#396](https://github.com/bambash/spork/issues/396)) ([98d6fe9](https://github.com/bambash/spork/commit/98d6fe9fd061c9c9c223b53adb11cf54542f5a0c)), refs [#303](https://github.com/bambash/spork/issues/303)
* **chat:** let a message wait for a model that loads ([#375](https://github.com/bambash/spork/issues/375)) ([f35482c](https://github.com/bambash/spork/commit/f35482c49925e6de4e05f3ffef7c0c922b1a5311))
* **chat:** show how much of the prompt the engine has read ([#344](https://github.com/bambash/spork/issues/344)) ([d459fdc](https://github.com/bambash/spork/commit/d459fdc297acd3340486a5893429fa106ca61294)), refs [#304](https://github.com/bambash/spork/issues/304)
* **chats:** keep instructions, temperature and the longest reply with a conversation ([#321](https://github.com/bambash/spork/issues/321)) ([e3c78c1](https://github.com/bambash/spork/commit/e3c78c16732543074d7a3a184764febcbc0fe494)), refs [#300](https://github.com/bambash/spork/issues/300)
* **chats:** keep the conversations of the workbench in the daemon ([#269](https://github.com/bambash/spork/issues/269)) ([5387318](https://github.com/bambash/spork/commit/53873189dcc5b123d2712e153ce9a15b0b75fbb6)), refs [#264](https://github.com/bambash/spork/issues/264)
* **chat:** turn the thinking of a model off from the message box ([#354](https://github.com/bambash/spork/issues/354)) ([9952c60](https://github.com/bambash/spork/commit/9952c6043a766d536a59ce9cea8a26755f523ae9)), refs [#309](https://github.com/bambash/spork/issues/309)
* **config:** name the further addresses at which other devices reach Spork ([#491](https://github.com/bambash/spork/issues/491)) ([3c96155](https://github.com/bambash/spork/commit/3c961551cb40c629d32136a3216f8677e523ac9e)), refs [#483](https://github.com/bambash/spork/issues/483)
* **doctor:** check the state file of the fleet ([#373](https://github.com/bambash/spork/issues/373)) ([c123222](https://github.com/bambash/spork/commit/c12322243cce02eb01c17ae9c4edc22fb92308e5)), refs [#343](https://github.com/bambash/spork/issues/343)
* **doctor:** check what Basalt needs from a Linux system ([#493](https://github.com/bambash/spork/issues/493)) ([3adc437](https://github.com/bambash/spork/commit/3adc4370a8b252c3147b6c9c53eb2c2a80c0aac3)), refs [#448](https://github.com/bambash/spork/issues/448)
* **doctor:** judge Linux with an RTX GPU, and check its driver ([#487](https://github.com/bambash/spork/issues/487)) ([048cb36](https://github.com/bambash/spork/commit/048cb36c35c92d0fcebc0415f4e70e3d658ad750))
* **doctor:** make an open home folder private, with an undo ([#288](https://github.com/bambash/spork/issues/288)) ([439643d](https://github.com/bambash/spork/commit/439643daf8602d766931b2f831b0e329e0006fb4)), refs [#239](https://github.com/bambash/spork/issues/239)
* **doctor:** say what another device needs under WSL2 ([#494](https://github.com/bambash/spork/issues/494)) ([ff738a6](https://github.com/bambash/spork/commit/ff738a6d0d0ad690603e82320e3201db813146e7)), refs [#483](https://github.com/bambash/spork/issues/483)
* **engine:** find out after a load whether a request can turn thinking off ([#335](https://github.com/bambash/spork/issues/335)) ([7e5810e](https://github.com/bambash/spork/commit/7e5810e192843f41663094b44a51c3827f981625)), refs [#309](https://github.com/bambash/spork/issues/309)
* **enginemgr:** offer an install only on a system that the engine has a release for ([#495](https://github.com/bambash/spork/issues/495)) ([de08931](https://github.com/bambash/spork/commit/de08931323f3ec333fe78e9a71e4bb37d1cb6f7b))
* **fake:** let the demo show an unload that is not confirmed ([#509](https://github.com/bambash/spork/issues/509)) ([b3dabb0](https://github.com/bambash/spork/commit/b3dabb0f0c98a8f2900a072375c313e414f0ce9e))
* **fit:** give the numbers of a catalog model before its download ([#351](https://github.com/bambash/spork/issues/351)) ([bcd57a6](https://github.com/bambash/spork/commit/bcd57a6bef630a121dbc092e28398e882004da8b))
* **fit:** rate a model on Linux without the Windows limits ([#329](https://github.com/bambash/spork/issues/329)) ([36962fd](https://github.com/bambash/spork/commit/36962fd431998a440d5ace8efde7717df5106e7d)), refs [#307](https://github.com/bambash/spork/issues/307)
* **fit:** say when the weights of a pack are larger than the GPU memory ([#504](https://github.com/bambash/spork/issues/504)) ([ac3cf58](https://github.com/bambash/spork/commit/ac3cf5847bcbd5bf39f6f60d09c6b746fef5f68c)), refs [#459](https://github.com/bambash/spork/issues/459)
* **fleet:** end the recorded processes of an engine after a daemon restart ([#298](https://github.com/bambash/spork/issues/298)) ([3f57fe3](https://github.com/bambash/spork/commit/3f57fe3a7e19080c81fb6af01bfba6c7e701fe76)), refs [#242](https://github.com/bambash/spork/issues/242)
* **fleet:** refuse a load that the engine copy cannot run, before anything stops ([#331](https://github.com/bambash/spork/issues/331)) ([854a0a8](https://github.com/bambash/spork/commit/854a0a8ba1097fa4a96756d59328b4e7b3d58653)), refs [#45](https://github.com/bambash/spork/issues/45)
* **fleet:** replace the loaded model after its replies end ([#342](https://github.com/bambash/spork/issues/342)) ([5c11f54](https://github.com/bambash/spork/commit/5c11f54f908d87023dec01ab3b9fe742acfb0a25)), refs [#310](https://github.com/bambash/spork/issues/310)
* **fleet:** say on the wire that an unload is not confirmed ([#503](https://github.com/bambash/spork/issues/503)) ([b890d85](https://github.com/bambash/spork/commit/b890d85ed4c56fe9948ab31d24307953dd406444))
* **gateway:** resolve an owner's short name for a model ([#463](https://github.com/bambash/spork/issues/463)) ([fb9e158](https://github.com/bambash/spork/commit/fb9e15864fd7975510be3b3432dfaa801d65a68e)), refs [#64](https://github.com/bambash/spork/issues/64)
* **machine:** read the device and the system on Linux, and name the kind of memory ([#475](https://github.com/bambash/spork/issues/475)) ([9920340](https://github.com/bambash/spork/commit/99203401802d247c91c26d4286a860d4c0a6dcf4))
* **prep:** end the processes that a converter leaves ([#313](https://github.com/bambash/spork/issues/313)) ([bc4af46](https://github.com/bambash/spork/commit/bc4af4689075c51ccee00692b0607087711df439)), refs [#243](https://github.com/bambash/spork/issues/243)
* **setup:** say whether a model fits before the download ([#287](https://github.com/bambash/spork/issues/287)) ([27b4163](https://github.com/bambash/spork/commit/27b4163dcd7bcae8869b269e3864494db58da9ef)), refs [#246](https://github.com/bambash/spork/issues/246)
* **usage:** show reply speed on Home and on the Usage page ([#341](https://github.com/bambash/spork/issues/341)) ([026ae99](https://github.com/bambash/spork/commit/026ae991feb17bba855d2953a03dd442d530239a)), refs [#302](https://github.com/bambash/spork/issues/302)
* **web:** edit the further addresses on the Settings page ([#500](https://github.com/bambash/spork/issues/500)) ([3ddd5e0](https://github.com/bambash/spork/commit/3ddd5e0b9165c0ea9fc6f0d68ac9154dfd87a042)), refs [#483](https://github.com/bambash/spork/issues/483)
* **web:** edit the last message of a conversation and send it again ([#333](https://github.com/bambash/spork/issues/333)) ([2edd595](https://github.com/bambash/spork/commit/2edd5953afbba094af996a40b493b73924082f7c)), refs [#305](https://github.com/bambash/spork/issues/305)
* **web:** give the chat page the layout of a chat app ([#268](https://github.com/bambash/spork/issues/268)) ([c66d3f9](https://github.com/bambash/spork/commit/c66d3f97a343a43b95e5fdef6d1eadadb5f989a6)), refs [#265](https://github.com/bambash/spork/issues/265)
* **web:** keep the conversations of the chat page ([#282](https://github.com/bambash/spork/issues/282)) ([cdfe4bf](https://github.com/bambash/spork/commit/cdfe4bfd296a093255eff30d8df4248fc5b13313)), refs [#266](https://github.com/bambash/spork/issues/266)
* **web:** load and unload a model from its row on the Models page ([#319](https://github.com/bambash/spork/issues/319)) ([fa0a3fe](https://github.com/bambash/spork/commit/fa0a3fe9b2db732a917487b263287c7be75bdd49))
* **web:** make Discover and Engines tabs of the Models page ([#374](https://github.com/bambash/spork/issues/374)) ([b36ed55](https://github.com/bambash/spork/commit/b36ed55371c995f578b590e5fddca9aa7e3cf117)), refs [#306](https://github.com/bambash/spork/issues/306)
* **web:** move the rest of the Serve page to the Models page ([#348](https://github.com/bambash/spork/issues/348)) ([8760d03](https://github.com/bambash/spork/commit/8760d03ae0f3876cad4dcb0033fc8763b8dd4976))
* **web:** name the GPU of a benchmark, and mark two results from different machines ([#490](https://github.com/bambash/spork/issues/490)) ([9d38ea1](https://github.com/bambash/spork/commit/9d38ea1e925949944f4595cd5ef386f974116f8a)), refs [#450](https://github.com/bambash/spork/issues/450)
* **web:** open an engine or a Hugging Face repo from its address ([#411](https://github.com/bambash/spork/issues/411)) ([74dd4e7](https://github.com/bambash/spork/commit/74dd4e7606a4bf24c30a5fd8591368ccd999ac85))
* **web:** put the model in the message box and drop the chat title ([#314](https://github.com/bambash/spork/issues/314)) ([1059fba](https://github.com/bambash/spork/commit/1059fbae792e2cdd04602f79cedadf6305f7894d))
* **web:** rename and filter conversations, and choose the model ([#290](https://github.com/bambash/spork/issues/290)) ([066b2ce](https://github.com/bambash/spork/commit/066b2cebd14fcd14655077058891d67bd884bf2e)), refs [#266](https://github.com/bambash/spork/issues/266)
* **web:** replace the loaded model with one request from the Models page ([#362](https://github.com/bambash/spork/issues/362)) ([eef7e28](https://github.com/bambash/spork/commit/eef7e28beaaa0ca07cd68b1907d7e7388aaa1775)), refs [#310](https://github.com/bambash/spork/issues/310)
* **web:** show an engine that Spork does not install on this system as one line ([#498](https://github.com/bambash/spork/issues/498)) ([33a91f8](https://github.com/bambash/spork/commit/33a91f8987e29ac9bc24bc2f472a0cd14a4f8704))
* **web:** show favorites and downloads in the table of models ([#336](https://github.com/bambash/spork/issues/336)) ([a2f4894](https://github.com/bambash/spork/commit/a2f4894d08bd0a0bf99443ae7ce38c725a81e171))
* **web:** show the loaded model, the numbers of today and usage on Home ([#317](https://github.com/bambash/spork/issues/317)) ([74fc5dc](https://github.com/bambash/spork/commit/74fc5dcdd2397bb73466a92b0b38259d85594634))
* **web:** show the memory fit on the catalog cards ([#357](https://github.com/bambash/spork/issues/357)) ([70c10c5](https://github.com/bambash/spork/commit/70c10c56c16b8c93ea38efa84677048d437bc406)), refs [#295](https://github.com/bambash/spork/issues/295)
* **web:** show the name to use for a model, and set a short one ([#481](https://github.com/bambash/spork/issues/481)) ([277d454](https://github.com/bambash/spork/commit/277d45401413261ba8cfd7a0551d943a91a3c582)), refs [#64](https://github.com/bambash/spork/issues/64)
* **winsys:** read memory and free disk space on Linux ([#324](https://github.com/bambash/spork/issues/324)) ([641204c](https://github.com/bambash/spork/commit/641204c3b4c434f9ebf0f28da0afd461a054d7e9)), refs [#307](https://github.com/bambash/spork/issues/307)


### Fixes

* **advisor:** give Linux causes and steps after a failed load ([#467](https://github.com/bambash/spork/issues/467)) ([8bf2256](https://github.com/bambash/spork/commit/8bf2256eb319b12cd79ed23469a4c22820530b2b)), refs [#449](https://github.com/bambash/spork/issues/449)
* **advisor:** say when the weights leave no GPU memory for the context ([#497](https://github.com/bambash/spork/issues/497)) ([62d30c6](https://github.com/bambash/spork/commit/62d30c6c07a572186462f7231b3dc788b20fe4f3))
* **api:** answer state_unreadable when the admin token cannot be read ([#416](https://github.com/bambash/spork/issues/416)) ([b3794b1](https://github.com/bambash/spork/commit/b3794b100e7bfacbaad2c2276a8dc5746578ed6c))
* **api:** keep the sessions of other devices while the password file cannot be read ([#412](https://github.com/bambash/spork/issues/412)) ([d400554](https://github.com/bambash/spork/commit/d400554c6b813dc25d2c49cc623d996b4403d9d3))
* **api:** limit the time of a request body and log a broken reply ([#403](https://github.com/bambash/spork/issues/403)) ([fdbfb8b](https://github.com/bambash/spork/commit/fdbfb8b5884f48b5ea5a1438223cd44d2e86538e))
* cancel only a queued load on the Models page, and name a model that had loaded ([#393](https://github.com/bambash/spork/issues/393)) ([35a43f4](https://github.com/bambash/spork/commit/35a43f4e1dfadb2f1ae554289e3123c80030b57e)), refs [#388](https://github.com/bambash/spork/issues/388)
* **chat:** close the smaller points of a message to any model ([#424](https://github.com/bambash/spork/issues/424)) ([a780c84](https://github.com/bambash/spork/commit/a780c84ee5dc5e81013fc459dbfcaeeb959be74c)), refs [#419](https://github.com/bambash/spork/issues/419)
* **chat:** hold the message box until a stop has sent its cancel ([#441](https://github.com/bambash/spork/issues/441)) ([9630b68](https://github.com/bambash/spork/commit/9630b685b1701485b2cb92e6dcc35c2ac5aae612)), refs [#431](https://github.com/bambash/spork/issues/431)
* **chats:** follow files that change outside Spork ([#279](https://github.com/bambash/spork/issues/279)) ([d2cd1c9](https://github.com/bambash/spork/commit/d2cd1c97e4fb78a2df66e52321f91be850f99bd3)), refs [#271](https://github.com/bambash/spork/issues/271)
* **cli:** never cancel a load that is ready or has ended ([#383](https://github.com/bambash/spork/issues/383)) ([a9abae0](https://github.com/bambash/spork/commit/a9abae0f68462e2eb088f15ca05e9cbe02add55a)), refs [#361](https://github.com/bambash/spork/issues/361)
* **cli:** say why a model waits and how a load ended ([#413](https://github.com/bambash/spork/issues/413)) ([41b8de1](https://github.com/bambash/spork/commit/41b8de14276699302777b28bab7d1cde41316d5c)), refs [#399](https://github.com/bambash/spork/issues/399)
* **config:** refuse a gateway host with a zone ([#420](https://github.com/bambash/spork/issues/420)) ([93af541](https://github.com/bambash/spork/commit/93af541427482481a0d11edd58d6db24a0a0daf5)), refs [#407](https://github.com/bambash/spork/issues/407)
* **config:** refuse a loopback gateway host that the gateway does not hold ([#401](https://github.com/bambash/spork/issues/401)) ([509792c](https://github.com/bambash/spork/commit/509792c4f8d242a3f663b4556a98abe6e090d90a))
* **doctor:** use true words on Linux and leave out the checks of Windows facts ([#347](https://github.com/bambash/spork/issues/347)) ([de7d7ff](https://github.com/bambash/spork/commit/de7d7ff085df3fc6e0b8ab875b6d12f4d75ed6e9))
* **enginemgr:** decide a cuBLAS failure from the status of the check ([#280](https://github.com/bambash/spork/issues/280)) ([b7b8711](https://github.com/bambash/spork/commit/b7b8711b35561fe9291dce051d50aa7bdbd8b0ef)), refs [#272](https://github.com/bambash/spork/issues/272)
* **enginemgr:** scrub escaped paths and keep the output of a check that did not end ([#297](https://github.com/bambash/spork/issues/297)) ([f1a8bee](https://github.com/bambash/spork/commit/f1a8bee03a4d2e11b2248b8701c63412db025828)), refs [#283](https://github.com/bambash/spork/issues/283)
* **engines:** raise and resolve no update notice from unread records ([#462](https://github.com/bambash/spork/issues/462)) ([353ad21](https://github.com/bambash/spork/commit/353ad21a83c3620e027c8c5ffd1325c9ce3a8393))
* **engine:** trust an architecture table only when one file holds every anchor ([#391](https://github.com/bambash/spork/issues/391)) ([e79af24](https://github.com/bambash/spork/commit/e79af24f90f463ecb98b78e563a5627406aa0812)), refs [#337](https://github.com/bambash/spork/issues/337)
* **fetch:** keep a part file when its side file cannot be read ([#421](https://github.com/bambash/spork/issues/421)) ([6036d64](https://github.com/bambash/spork/commit/6036d6492d9a7ad79ff19bfb0639588fbca1ed22)), refs [#386](https://github.com/bambash/spork/issues/386)
* **fit:** rate an uncapped Basalt pack at the 80 GB split from its measured load ([#318](https://github.com/bambash/spork/issues/318)) ([35cb9bf](https://github.com/bambash/spork/commit/35cb9bf40bfa13a1f735f8ada5c5ac03ff98e304)), refs [#294](https://github.com/bambash/spork/issues/294)
* **fleet:** keep a load whose unload has started when a cancel arrives ([#408](https://github.com/bambash/spork/issues/408)) ([69423c2](https://github.com/bambash/spork/commit/69423c2bef0ea55e7fd92d8acaf52233b0f0eb5a)), refs [#402](https://github.com/bambash/spork/issues/402)
* **fleet:** keep a ready engine while its key file cannot be read ([#395](https://github.com/bambash/spork/issues/395)) ([0017aa9](https://github.com/bambash/spork/commit/0017aa9e602cbad7dd10e3620c204a6de79e0377)), refs [#370](https://github.com/bambash/spork/issues/370)
* **fleet:** keep the saved settings and the sessions when they cannot be read ([#392](https://github.com/bambash/spork/issues/392)) ([4a84e57](https://github.com/bambash/spork/commit/4a84e579d7622347fe13d14629511adad8710111))
* **fleet:** leave the memory of an ended engine out of the fit reading ([#277](https://github.com/bambash/spork/issues/277)) ([4b2b02a](https://github.com/bambash/spork/commit/4b2b02a5140855299dc3987d2fb8e9b5b26d9c9b)), refs [#255](https://github.com/bambash/spork/issues/255)
* **fleet:** name an engine process that was left running ([#377](https://github.com/bambash/spork/issues/377)) ([6d1ea42](https://github.com/bambash/spork/commit/6d1ea42d9344cc1958b828b47f4dae5c22ce2a59))
* **fleet:** name the processes that still run in the message of a left process ([#482](https://github.com/bambash/spork/issues/482)) ([01abf63](https://github.com/bambash/spork/commit/01abf63cbbdf1b999f0d83f1940a255376007712)), refs [#381](https://github.com/bambash/spork/issues/381)
* **fleet:** refuse a start when a damaged state file cannot be moved aside ([#414](https://github.com/bambash/spork/issues/414)) ([308f845](https://github.com/bambash/spork/commit/308f845dcf15b38843f67b9661137e2453ac2551))
* **fleet:** refuse to start when the state file cannot be read ([#369](https://github.com/bambash/spork/issues/369)) ([8867d76](https://github.com/bambash/spork/commit/8867d760239bf0baa33885c822bc941a87a8c40d))
* **fleet:** take back an engine whose launcher replaced itself ([#284](https://github.com/bambash/spork/issues/284)) ([d8c2dd7](https://github.com/bambash/spork/commit/d8c2dd7a83961f760794e1ed814eb299bd142448)), refs [#278](https://github.com/bambash/spork/issues/278)
* **fleet:** take over an unproven engine only after an answer for its key ([#469](https://github.com/bambash/spork/issues/469)) ([08b8c38](https://github.com/bambash/spork/commit/08b8c382025e80b5a737efcad6cccb42cda0a730))
* **fleet:** wait in Close for the save of a policy or a stop ([#363](https://github.com/bambash/spork/issues/363)) ([86b4023](https://github.com/bambash/spork/commit/86b40235a93dd41c24dc6e0553de4d4f86e34da0)), refs [#338](https://github.com/bambash/spork/issues/338)
* **gateway:** count a failed load on demand as failed, and frame each error in a stream ([#468](https://github.com/bambash/spork/issues/468)) ([ff13b33](https://github.com/bambash/spork/commit/ff13b3372721fc9d213a8673cf904c343d73915e)), refs [#458](https://github.com/bambash/spork/issues/458)
* **gateway:** drain no pinned model for a load that the pin refuses ([#394](https://github.com/bambash/spork/issues/394)) ([8ea7b59](https://github.com/bambash/spork/commit/8ea7b5940575f40ca1f6ed1aefcec59db60c4c1a)), refs [#378](https://github.com/bambash/spork/issues/378)
* **gateway:** end a body that stops and keep room for small bodies ([#398](https://github.com/bambash/spork/issues/398)) ([dc65853](https://github.com/bambash/spork/commit/dc6585397f3826237702627f5286c48abd954ba6))
* **gateway:** end a request whose body arrives too slowly ([#364](https://github.com/bambash/spork/issues/364)) ([773feb4](https://github.com/bambash/spork/commit/773feb43226adad33b6a80ee8f00eec696449423))
* **gateway:** give the true reason when an unload is not confirmed ([#513](https://github.com/bambash/spork/issues/513)) ([fd22c73](https://github.com/bambash/spork/commit/fd22c73a8b523cafcc62e100fbe675a11f9c0966))
* **gateway:** keep caller credentials and CORS headers out, and log a broken reply as an error ([#327](https://github.com/bambash/spork/issues/327)) ([c2fc669](https://github.com/bambash/spork/commit/c2fc669b66ce4ca60ee3613004928ef5588760a0)), refs [#38](https://github.com/bambash/spork/issues/38)
* **gateway:** pass only known query names to an engine ([#405](https://github.com/bambash/spork/issues/405)) ([d9c31e0](https://github.com/bambash/spork/commit/d9c31e06a598f2aab29996597bf10b22510713a8)), refs [#376](https://github.com/bambash/spork/issues/376)
* **gateway:** refuse a load that cannot run before the running model drains ([#379](https://github.com/bambash/spork/issues/379)) ([659226b](https://github.com/bambash/spork/commit/659226b8d2c11e0a2abe916d23bfefed89480289)), refs [#337](https://github.com/bambash/spork/issues/337)
* **gateway:** say that a pin refused a load, and send no Retry-After ([#410](https://github.com/bambash/spork/issues/410)) ([2b8ec84](https://github.com/bambash/spork/commit/2b8ec84444d33f194235cbe0aa0016992a6474c8))
* **gateway:** say why a draft model is refused when load on demand is off ([#276](https://github.com/bambash/spork/issues/276)) ([6e0c9ad](https://github.com/bambash/spork/commit/6e0c9add1316ab29653deef835caa954c75d4087)), refs [#244](https://github.com/bambash/spork/issues/244)
* **gateway:** write the last uses of the API keys at a stop ([#422](https://github.com/bambash/spork/issues/422)) ([6fa6992](https://github.com/bambash/spork/commit/6fa699244a2b5f4a24f863f1cab98e74e484db27))
* **hub:** keep the download list and read it again without a restart ([#417](https://github.com/bambash/spork/issues/417)) ([20266c2](https://github.com/bambash/spork/commit/20266c2afe0f192bc70ec0bf6ad26b5e9adc812d))
* **integrations:** give back at Undo only the rights that the file still has ([#358](https://github.com/bambash/spork/issues/358)) ([af4947a](https://github.com/bambash/spork/commit/af4947a31b9f1072479f57cce0e35c29bee4d858)), refs [#322](https://github.com/bambash/spork/issues/322)
* **integrations:** give every failed proof of a settings file one refusal ([#472](https://github.com/bambash/spork/issues/472)) ([c3fea9c](https://github.com/bambash/spork/commit/c3fea9ce1650d295f505577dd029fd1174d2bfdb)), refs [#389](https://github.com/bambash/spork/issues/389)
* **integrations:** keep the access rights of a settings file and remove leftover temporary files ([#315](https://github.com/bambash/spork/issues/315)) ([0494bbd](https://github.com/bambash/spork/commit/0494bbdbe8b0501095e8c788f394b2db2d2195e5)), refs [#293](https://github.com/bambash/spork/issues/293)
* **integrations:** keep the group of a settings file and set rights only on the file that Spork wrote ([#352](https://github.com/bambash/spork/issues/352)) ([4a2da6b](https://github.com/bambash/spork/commit/4a2da6be29b7d99a818cd3951fccd950cfcbc25b))
* **integrations:** write no key into a file that other accounts can open ([#382](https://github.com/bambash/spork/issues/382)) ([5d18a24](https://github.com/bambash/spork/commit/5d18a241648ac962ec117f98ea4f01b0aa9e8efa)), refs [#350](https://github.com/bambash/spork/issues/350)
* **library:** list a GGUF file of an unknown type so that it can be deleted ([#281](https://github.com/bambash/spork/issues/281)) ([3740fcc](https://github.com/bambash/spork/commit/3740fccf9d14dd1b3fd8c1bf1564fb5dbc3877df)), refs [#245](https://github.com/bambash/spork/issues/245)
* name the Engines and Discover tabs in the messages and the docs ([#384](https://github.com/bambash/spork/issues/384)) ([42195d9](https://github.com/bambash/spork/commit/42195d95ee17df9ac82504842c32d73bb25e0490)), refs [#306](https://github.com/bambash/spork/issues/306)
* name the Models page in the messages of the daemon and the command line ([#359](https://github.com/bambash/spork/issues/359)) ([579ed92](https://github.com/bambash/spork/commit/579ed92887a98221dc8c1a1f2303966e20bd7a44)), refs [#301](https://github.com/bambash/spork/issues/301)
* **notify:** keep the notices, the usage and the last-use times when they cannot be read ([#404](https://github.com/bambash/spork/issues/404)) ([637ca8a](https://github.com/bambash/spork/commit/637ca8a476be29a7e412819b59a08e51df67cc7e)), refs [#345](https://github.com/bambash/spork/issues/345)
* **notify:** tell an open page when the notification file joins the list ([#423](https://github.com/bambash/spork/issues/423)) ([b3edace](https://github.com/bambash/spork/commit/b3edacef20ace090a2de0d10255f5d104de3aebc))
* **prep:** answer state_unreadable while the prep state is unknown ([#457](https://github.com/bambash/spork/issues/457)) ([bb84870](https://github.com/bambash/spork/commit/bb84870cdd0ae7ebb54ccab1e27907911effee1d))
* **prep:** keep the boot ID with the preparation record and the run file ([#325](https://github.com/bambash/spork/issues/325)) ([125e5c9](https://github.com/bambash/spork/commit/125e5c990adc3d04491890d3d0ab0ad52d7860f9)), refs [#292](https://github.com/bambash/spork/issues/292)
* **proc:** signal a Linux process group through a process descriptor ([#461](https://github.com/bambash/spork/issues/461)) ([8bdc312](https://github.com/bambash/spork/commit/8bdc312052fdc3d6064ffba3ad4876f7ddd1c475))
* **site:** show the workbench with its new rail and tabs ([#428](https://github.com/bambash/spork/issues/428)) ([a1c1a2b](https://github.com/bambash/spork/commit/a1c1a2bdc0be56ca592ff75b556e19a162cf04b5)), refs [#387](https://github.com/bambash/spork/issues/387)
* **store:** keep the path out of write errors, and bound a read ([#438](https://github.com/bambash/spork/issues/438)) ([bba7906](https://github.com/bambash/spork/commit/bba790634c2e6ca075f33dbd24688444880b9626))
* **store:** keep the prep state and the engine records when they cannot be read ([#380](https://github.com/bambash/spork/issues/380)) ([212094b](https://github.com/bambash/spork/commit/212094b4ac264067ebc20d84cc02d2af62d475fd))
* **store:** write every secret file through a named owner-only write ([#285](https://github.com/bambash/spork/issues/285)) ([5463b1c](https://github.com/bambash/spork/commit/5463b1c1ce1fd75fdbed4639f955cb6c89475b22)), refs [#238](https://github.com/bambash/spork/issues/238)
* **usage:** name a held day of the history, and test the file names of the Doctor check ([#426](https://github.com/bambash/spork/issues/426)) ([e0567c8](https://github.com/bambash/spork/commit/e0567c804b3c03458d766543fd2c84ac6db675f8)), refs [#409](https://github.com/bambash/spork/issues/409)
* **usage:** name the day that a clear could not delete ([#480](https://github.com/bambash/spork/issues/480)) ([3dcd0b8](https://github.com/bambash/spork/commit/3dcd0b8974fc1d7515292caa18bd1de280278a4c)), refs [#385](https://github.com/bambash/spork/issues/385)
* **web:** drop the fit labels while no engine works, and keep the label at a second open ([#439](https://github.com/bambash/spork/issues/439)) ([21450df](https://github.com/bambash/spork/commit/21450df96caba4feb41fcb1490711cd9e24d2838)), refs [#400](https://github.com/bambash/spork/issues/400)
* **web:** keep notices off the message box of the Chat page ([#425](https://github.com/bambash/spork/issues/425)) ([4f745ab](https://github.com/bambash/spork/commit/4f745abcde5460b1ef9990f931fe9bcc8ded0ab7)), refs [#419](https://github.com/bambash/spork/issues/419)
* **web:** keep the chosen model of a conversation with no stored reply ([#340](https://github.com/bambash/spork/issues/340)) ([ab877a0](https://github.com/bambash/spork/commit/ab877a0e454ffcfbfd219353989728dec47f2874)), refs [#299](https://github.com/bambash/spork/issues/299)
* **web:** keep the focus when a popup closes or a newer one comes ([#442](https://github.com/bambash/spork/issues/442)) ([7e73739](https://github.com/bambash/spork/commit/7e737392b0efba408cbc93e15f07787a23797c39)), refs [#431](https://github.com/bambash/spork/issues/431)
* **web:** keep the named engine in view, and show only a repo ID as a heading ([#443](https://github.com/bambash/spork/issues/443)) ([afc03e0](https://github.com/bambash/spork/commit/afc03e0e1d12c6c2df4416ee1e9b7a5baa273e34)), refs [#429](https://github.com/bambash/spork/issues/429)
* **web:** keep the view and the focus of the chat page ([#296](https://github.com/bambash/spork/issues/296)) ([b5ea204](https://github.com/bambash/spork/commit/b5ea204e796fe8d2ee2ad95c23c8279dcca5251d)), refs [#270](https://github.com/bambash/spork/issues/270)
* **web:** name the model on the fit buttons, and keep the fit in place during a read ([#397](https://github.com/bambash/spork/issues/397)) ([fd9fb42](https://github.com/bambash/spork/commit/fd9fb425efeb756ccdc06bc82a70b5a7ccfcd1c2)), refs [#366](https://github.com/bambash/spork/issues/366)
* **web:** offer in setup only the engines that Spork installs ([#511](https://github.com/bambash/spork/issues/511)) ([7dcf193](https://github.com/bambash/spork/commit/7dcf193948d408fc275c1d59ee4dd655ad1b55bb))
* **web:** replace the history entry on an arrow key and keep the tab row in place ([#406](https://github.com/bambash/spork/issues/406)) ([5436fef](https://github.com/bambash/spork/commit/5436fefeca2fedcdd31d8ee0ab99aca6340bbc9f))
* **web:** say in setup when a pack is larger than the GPU memory ([#496](https://github.com/bambash/spork/issues/496)) ([b08c8f0](https://github.com/bambash/spork/commit/b08c8f060e207834a7f1e047045ce9d38fec7077))
* **web:** say that an unload is not confirmed when it refuses a load ([#445](https://github.com/bambash/spork/issues/445)) ([d073253](https://github.com/bambash/spork/commit/d07325370d175240e6012fa3d62d1150add326db)), refs [#431](https://github.com/bambash/spork/issues/431)
* **web:** scroll the navigation drawer instead of overlapping its parts ([#418](https://github.com/bambash/spork/issues/418)) ([3d5b439](https://github.com/bambash/spork/commit/3d5b439a051ec2c479dc6910008e2ed59ca37a99)), refs [#355](https://github.com/bambash/spork/issues/355)
* **web:** show an engine process that was left running on the Models page ([#390](https://github.com/bambash/spork/issues/390)) ([a9d886f](https://github.com/bambash/spork/commit/a9d886f13d7777e046b8608ff5833ad5da6dd227)), refs [#291](https://github.com/bambash/spork/issues/291)
* **webui:** tighten the content security policy and check it in a browser ([#328](https://github.com/bambash/spork/issues/328)) ([15f0a42](https://github.com/bambash/spork/commit/15f0a4213a35ac3ffae3fb0c679adab75047aa95)), refs [#41](https://github.com/bambash/spork/issues/41)
* **web:** use true words on Linux in the workbench and in prep ([#349](https://github.com/bambash/spork/issues/349)) ([4bc71cd](https://github.com/bambash/spork/commit/4bc71cd8c621b665ce039c155b35fbb8d89312c9))


### Performance

* **gateway:** hold a request body once and bound the bytes of all requests ([#371](https://github.com/bambash/spork/issues/371)) ([02d70b0](https://github.com/bambash/spork/commit/02d70b0d9fd34dc859c02f6709e4b2143fea40d4)), refs [#38](https://github.com/bambash/spork/issues/38)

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
