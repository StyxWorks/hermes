# Changelog

All notable changes to this project are documented in this file, driven by
[Conventional Commits](https://www.conventionalcommits.org/) and generated
via [GoReleaser](https://goreleaser.com/) on every tagged release.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.0.0/),
and this project adheres to [Semantic Versioning](https://semver.org/).

## [0.18.0](https://github.com/StyxWorks/hermes/compare/v0.17.1...v0.18.0) (2027-01-01)


### Features

* **transport:** extract "msg" as a provider error hint ([91b5057](https://github.com/StyxWorks/hermes/commit/91b505745021b3d85832f90f1c7cf061f4cd5ef2))
* **zulip:** add the Zulip sender ([11acc06](https://github.com/StyxWorks/hermes/commit/11acc0647966a5a7f0c5a69f881261ef2fca687f))
* **zulip:** add Zulip notification provider ([#223](https://github.com/StyxWorks/hermes/issues/223)) ([#363](https://github.com/StyxWorks/hermes/issues/363)) ([387f3a4](https://github.com/StyxWorks/hermes/commit/387f3a4f00f30a53a1f0080cbb11109a6f06fa2f))
* **zulip:** register and describe the Zulip provider ([36205c6](https://github.com/StyxWorks/hermes/commit/36205c668c60a39c49a793f8df3ff5d02761ecf3))


### Bug Fixes

* **deps:** update module github.com/creack/pty to v1.1.25 ([e4cc2b4](https://github.com/StyxWorks/hermes/commit/e4cc2b4af2d4df1812f39ac4dfd3f93e59a8a4b3))
* **deps:** update module github.com/creack/pty to v1.1.25 ([#361](https://github.com/StyxWorks/hermes/issues/361)) ([0782428](https://github.com/StyxWorks/hermes/commit/0782428043bd686a627eb59c3ed902cfd2c6bb32))
* **deps:** update module github.com/xo/terminfo to v1.7.0 ([90a9a22](https://github.com/StyxWorks/hermes/commit/90a9a22fe543768be38287d923b511edf63f02fb))
* **deps:** update module github.com/xo/terminfo to v1.7.0 ([#358](https://github.com/StyxWorks/hermes/issues/358)) ([18e8ae7](https://github.com/StyxWorks/hermes/commit/18e8ae7208c7c29e99051c5ffee2e35e787dfaf7))

## [0.17.1](https://github.com/StyxWorks/hermes/compare/v0.17.0...v0.17.1) (2026-12-29)


### Bug Fixes

* **deps:** update module github.com/xo/terminfo to v1.5.0 ([#344](https://github.com/StyxWorks/hermes/issues/344)) ([5ee640c](https://github.com/StyxWorks/hermes/commit/5ee640c189d0082d1d6ee4cfb7c998979f185ba8))

## [0.17.0](https://github.com/StyxWorks/hermes/compare/v0.16.0...v0.17.0) (2026-12-29)


### Features

* add a guarded dialer and the direct connection kind ([#341](https://github.com/StyxWorks/hermes/issues/341)) ([5283d82](https://github.com/StyxWorks/hermes/commit/5283d827c2ce11025af2ffe9cb01413dcc17ea2f))
* **notify:** add the direct connection kind ([aeb7380](https://github.com/StyxWorks/hermes/commit/aeb73805d73bbcd39e7c1adaa01fd5a799566b6d))
* **transport:** add a dialer that refuses private addresses ([35599ec](https://github.com/StyxWorks/hermes/commit/35599ec86639e20b45155e103879a02a9ba56244))

## [0.16.0](https://github.com/StyxWorks/hermes/compare/v0.15.0...v0.16.0) (2026-12-29)


### Features

* **transport:** redact secrets sent in form-encoded bodies ([5dc28e5](https://github.com/StyxWorks/hermes/commit/5dc28e58f611fe866a69e28d38afac2f46e69247))
* **webhook:** add a form-encoded body format ([9985b9b](https://github.com/StyxWorks/hermes/commit/9985b9b1b756d08fec825011dcdd84a7aca198d2))
* **webhook:** add a form-encoded body format ([#334](https://github.com/StyxWorks/hermes/issues/334)) ([3f66ab9](https://github.com/StyxWorks/hermes/commit/3f66ab9a08b9c8ecfceda9d36802df195c10f81a)), refs [#234](https://github.com/StyxWorks/hermes/issues/234)


### Bug Fixes

* **transport:** redact JSON-escaped echoes of form values ([ccc3e99](https://github.com/StyxWorks/hermes/commit/ccc3e99fbbaa9d8ae6187dcdfc18c8452769069b))

## [0.15.0](https://github.com/StyxWorks/hermes/compare/v0.14.0...v0.15.0) (2026-12-29)


### Features

* **transport:** add custom request headers, redacted and origin-bound ([574bd68](https://github.com/StyxWorks/hermes/commit/574bd68f4588da1499f2cef346f6d748d5bc08e8))
* **webhook:** add custom request headers and a configurable method ([898237c](https://github.com/StyxWorks/hermes/commit/898237cb2231a2f03c9a3683035f39388e762b28))
* **webhook:** add custom request headers and a configurable method ([#328](https://github.com/StyxWorks/hermes/issues/328)) ([121070a](https://github.com/StyxWorks/hermes/commit/121070a7a48ce9262fde4916d6a269ffb8a8ff3d)), refs [#308](https://github.com/StyxWorks/hermes/issues/308)


### Bug Fixes

* **deps:** update module charm.land/lipgloss/v2 to v2.1.2 ([aadcfc5](https://github.com/StyxWorks/hermes/commit/aadcfc578c7c9d29f13cc20c71cf927e5293deec))
* **deps:** update module charm.land/lipgloss/v2 to v2.1.2 ([#326](https://github.com/StyxWorks/hermes/issues/326)) ([98ca62a](https://github.com/StyxWorks/hermes/commit/98ca62a36f39d30968742d99482921181046ed61))
* **deps:** update module github.com/charmbracelet/x/ansi to v0.12.3 ([5360292](https://github.com/StyxWorks/hermes/commit/5360292e1ac479ea4c33eff1a0b86a31f9a6c35e))
* **deps:** update module github.com/charmbracelet/x/ansi to v0.12.3 ([#324](https://github.com/StyxWorks/hermes/issues/324)) ([a4e0241](https://github.com/StyxWorks/hermes/commit/a4e0241bf0731f1b2bb5d3c0e79524ae0091e4d8))
* **deps:** update module github.com/charmbracelet/x/ansi to v0.12.4 ([05593a1](https://github.com/StyxWorks/hermes/commit/05593a163b570217a206b5da2ecd9ede0198dedb))
* **deps:** update module github.com/charmbracelet/x/ansi to v0.12.4 ([#327](https://github.com/StyxWorks/hermes/issues/327)) ([7791e9e](https://github.com/StyxWorks/hermes/commit/7791e9ea86db82ef0f3525e7803ae9bdf9b764ba))
* **transport:** cover more Basic credential forms in header redaction ([6e0c5a0](https://github.com/StyxWorks/hermes/commit/6e0c5a0f34533ec800d4f77c9cba931198c0b0fa))

## [0.14.0](https://github.com/StyxWorks/hermes/compare/v0.13.0...v0.14.0) (2026-12-28)


### Features

* **transport:** let the response status decide when the body is incomplete ([5584649](https://github.com/StyxWorks/hermes/commit/5584649136e9107421311bd9f835fc87ebd6fe9f))
* **transport:** let the response status decide when the body is incomplete ([2b30c6e](https://github.com/StyxWorks/hermes/commit/2b30c6ecabab0d1862eb354a2febe8a840aa4656))
* **transport:** let the response status decide when the body is incomplete ([#310](https://github.com/StyxWorks/hermes/issues/310)) ([3975fff](https://github.com/StyxWorks/hermes/commit/3975fffdf6531f76170f7b20e70d2ed4c7644a62))


### Bug Fixes

* **transport:** handle status 101 without reading the body ([#313](https://github.com/StyxWorks/hermes/issues/313)) ([04aa9e6](https://github.com/StyxWorks/hermes/commit/04aa9e63d374d163707c653715e2d39712877c73))
* **transport:** report status 101 without reading the body ([2020560](https://github.com/StyxWorks/hermes/commit/20205608c4a3e94afd6d4574a62fdaf1b092be81))
* **transport:** return an empty body for status 101 from HTTPClient ([12d3090](https://github.com/StyxWorks/hermes/commit/12d3090a471a893a7d3963830681d7661b6b492d))

## [0.13.0](https://github.com/StyxWorks/hermes/compare/v0.12.1...v0.13.0) (2026-12-28)


### Features

* add the Trigv provider ([#292](https://github.com/StyxWorks/hermes/issues/292)) ([6c78bbd](https://github.com/StyxWorks/hermes/commit/6c78bbdcbafbdeeca65eeeb42662797542684577))
* add the Trigv sender ([92d9217](https://github.com/StyxWorks/hermes/commit/92d92178560ff5691c4cdee58150bd3aefb70e66)), refs [#12](https://github.com/StyxWorks/hermes/issues/12)
* register and describe the Trigv provider ([3580984](https://github.com/StyxWorks/hermes/commit/358098436af1aca874f8326f48a33a271a291a4d)), refs [#12](https://github.com/StyxWorks/hermes/issues/12)
* **transport:** allow the Accept outbound header ([5678a8a](https://github.com/StyxWorks/hermes/commit/5678a8a9928f0fb78b493936a48b1ef77fdf8673)), refs [#12](https://github.com/StyxWorks/hermes/issues/12)


### Bug Fixes

* **deps:** update module github.com/bmatcuk/doublestar/v4 to v4.10.8 ([80bac26](https://github.com/StyxWorks/hermes/commit/80bac26e840e65c8e748283ad650a62c96af3ce0))
* **deps:** update module github.com/bmatcuk/doublestar/v4 to v4.10.8 ([#293](https://github.com/StyxWorks/hermes/issues/293)) ([d91d688](https://github.com/StyxWorks/hermes/commit/d91d688de8fbb1c378e7ab29894c2f9dcbfca1b1))
* **deps:** update module github.com/bmatcuk/doublestar/v4 to v4.10.9 ([26f0f6d](https://github.com/StyxWorks/hermes/commit/26f0f6dc317fcba736d5aac1e97c12fa7a36079b))
* **deps:** update module github.com/bmatcuk/doublestar/v4 to v4.10.9 ([#294](https://github.com/StyxWorks/hermes/issues/294)) ([675972e](https://github.com/StyxWorks/hermes/commit/675972ec5219f274b93b234a729bcdf78125ec2d))
* **deps:** update module github.com/urfave/cli/v3 to v3.17.0 ([05b174d](https://github.com/StyxWorks/hermes/commit/05b174d13c1b0a394b10d6c845bc403e06a72d06))
* **deps:** update module github.com/urfave/cli/v3 to v3.17.0 ([#295](https://github.com/StyxWorks/hermes/issues/295)) ([b69809e](https://github.com/StyxWorks/hermes/commit/b69809e9f99961caefcc834b69636138ff3cdfe8))
* **deps:** update module github.com/urfave/cli/v3 to v3.17.1 ([de2e711](https://github.com/StyxWorks/hermes/commit/de2e711780439e90edd2335274a7ef74d3b2dc67))
* **deps:** update module github.com/urfave/cli/v3 to v3.17.1 ([#300](https://github.com/StyxWorks/hermes/issues/300)) ([7d1fb06](https://github.com/StyxWorks/hermes/commit/7d1fb063a6c1eeda63fdcc10031fe158c58417a0))
* **deps:** update module github.com/xo/terminfo to v1.3.2 ([4d4b804](https://github.com/StyxWorks/hermes/commit/4d4b804153ae06e54e7a1b3872673efb6f288e1c))
* **deps:** update module github.com/xo/terminfo to v1.3.2 ([#291](https://github.com/StyxWorks/hermes/issues/291)) ([55eb40f](https://github.com/StyxWorks/hermes/commit/55eb40fe007dcc30fd54c82804b19b9ef62e5ba7))
* **deps:** update module github.com/xo/terminfo to v1.4.0 ([af71701](https://github.com/StyxWorks/hermes/commit/af717011cf0b40f6a985f8f720bf55360eed7482))
* **deps:** update module github.com/xo/terminfo to v1.4.0 ([1252259](https://github.com/StyxWorks/hermes/commit/125225952cd3cdd2036c74467dfa10f56941a5fc))
* update display name of the Apprise provider to "Apprise API" ([08de4fa](https://github.com/StyxWorks/hermes/commit/08de4fa273974dfbac24d1b75391ba438ae39f56))

## [0.12.1](https://github.com/StyxWorks/hermes/compare/v0.12.0...v0.12.1) (2026-12-25)


### Bug Fixes

* **deps:** update module github.com/urfave/cli/v3 to v3.16.3 ([#278](https://github.com/StyxWorks/hermes/issues/278)) ([d64940e](https://github.com/StyxWorks/hermes/commit/d64940e2f0d1e6e2c7dff3f4a6ce642c3b481d10))
* **transport:** block cloud platform and translated addresses ([7670f2a](https://github.com/StyxWorks/hermes/commit/7670f2a1f9992249e6ed163597ea9e45f28e2589))

## [0.12.0](https://github.com/StyxWorks/hermes/compare/v0.11.0...v0.12.0) (2026-12-24)


### ⚠ BREAKING CHANGES

* notify.New now rejects missing, malformed and wrong-typed settings, including a non-whole ttl and a list holding a non-string; and New and Send now reject a URL setting that is not http or https or has no host name, a webhook url or a telegram or pushover base_url with userinfo or a fragment, a telegram bot token or chat ID that is empty, a telegram token with other than letters, digits, _, -, :, a telegram or pushover base_url with a query, and a negative or out-of-range webpush ttl.

### Features

* add provider descriptions and setting errors ([14d3179](https://github.com/StyxWorks/hermes/commit/14d3179e0bc7e7fb71ef817583b70276b5dd490b))
* check settings when a provider is built ([f1e3368](https://github.com/StyxWorks/hermes/commit/f1e3368c64c423b3963142f78714278d333dc430))
* describe every built-in provider ([486f757](https://github.com/StyxWorks/hermes/commit/486f757f90b0921a7847dd5f3d23f0c02406290d))

## [0.11.0](https://github.com/StyxWorks/hermes/compare/v0.10.0...v0.11.0) (2026-12-24)


### Features

* **transport:** add Request.Secrets ([ce88196](https://github.com/StyxWorks/hermes/commit/ce881960dce460efdc15ad24b317bb69d0b2b0e7))


### Bug Fixes

* close gaps found in review of the delivery fixes ([291a28c](https://github.com/StyxWorks/hermes/commit/291a28ce2ee04df7cb02de42b64255dd2525d020))
* deliver the title in discord, slack and telegram ([7425014](https://github.com/StyxWorks/hermes/commit/74250149216e169b35e50785fc493df9635d4354))
* **email:** keep line breaks in the body ([0d1d824](https://github.com/StyxWorks/hermes/commit/0d1d824d6fdc7af32fc9e88abddbc4fa17b93098))
* keep configured secrets out of send errors ([6d51239](https://github.com/StyxWorks/hermes/commit/6d512395c97f26246ec08868dc09bdcdaa4ddb82))

## [0.10.0](https://github.com/StyxWorks/hermes/compare/v0.9.0...v0.10.0) (2026-12-24)


### ⚠ BREAKING CHANGES

* **matrix:** matrix's "homeserver_url" setting and Config.HomeserverURL are now "base_url" and Config.BaseURL.
* **gotify:** gotify's "url" setting and Config.URL are now "base_url" and Config.BaseURL, the server address; /message is appended unless the path already ends in it.

### Features

* **gotify:** replace the url setting with base_url ([49706be](https://github.com/StyxWorks/hermes/commit/49706be0bd0cf9e97932827bb8788de779f01352))
* **matrix:** replace the homeserver_url setting with base_url ([cc8e8b2](https://github.com/StyxWorks/hermes/commit/cc8e8b2a623d1f2414b187b2567d48d013cf4ae1))


### Bug Fixes

* **deps:** update dependency zensical to v0.1.8 ([00ab9c1](https://github.com/StyxWorks/hermes/commit/00ab9c138de9aa895fdc8a289006f7714580dbc5))
* **deps:** update dependency zensical to v0.1.8 ([#218](https://github.com/StyxWorks/hermes/issues/218)) ([ec94451](https://github.com/StyxWorks/hermes/commit/ec94451ccaba676bd677ab15560163cf201bc579))

## [0.9.0](https://github.com/StyxWorks/hermes/compare/v0.8.0...v0.9.0) (2026-12-24)


### Features

* add a guarded HTTP client and an opt-in Matrix encryptor ([#204](https://github.com/StyxWorks/hermes/issues/204)) ([3938188](https://github.com/StyxWorks/hermes/commit/3938188d983b25bfdb1ace89b590db04637dc0a7))
* add a guarded HTTP client to the transport ([0d42d1b](https://github.com/StyxWorks/hermes/commit/0d42d1b46fdc8d9ba23bebccfb89f2ff3191b1f9)), refs [#199](https://github.com/StyxWorks/hermes/issues/199)
* add an opt-in encryptor to the Matrix provider ([68c0368](https://github.com/StyxWorks/hermes/commit/68c0368510246a4d49d139fddd5e0ab732d3b905)), refs [#199](https://github.com/StyxWorks/hermes/issues/199)


### Bug Fixes

* check every query pair for authentication keys ([436cd94](https://github.com/StyxWorks/hermes/commit/436cd94c43e2635c7306a7ed64b60207f93121c0))
* check every query pair for authentication keys ([#206](https://github.com/StyxWorks/hermes/issues/206)) ([9ba93f7](https://github.com/StyxWorks/hermes/commit/9ba93f7000c91e10b0bdaf86d44a21388f703499))

## [0.8.0](https://github.com/StyxWorks/hermes/compare/v0.7.2...v0.8.0) (2026-12-24)


### Features

* add Matrix provider ([e5d8c46](https://github.com/StyxWorks/hermes/commit/e5d8c46c1e84e5e577311a273301b4d6fa1e615a)), refs [#15](https://github.com/StyxWorks/hermes/issues/15)
* add Matrix provider and PUT requests in the transport ([#200](https://github.com/StyxWorks/hermes/issues/200)) ([3b1cf9c](https://github.com/StyxWorks/hermes/commit/3b1cf9c08e34490603a463541f4ea299e5de9e8d))
* allow PUT requests in transport.Wrapper ([e260d30](https://github.com/StyxWorks/hermes/commit/e260d3032eaae52875f9c4162aa1cd83b0d107f2)), refs [#15](https://github.com/StyxWorks/hermes/issues/15)

## [0.7.2](https://github.com/StyxWorks/hermes/compare/v0.7.1...v0.7.2) (2026-12-23)


### Bug Fixes

* **render:** bound template rendering ([a5cc555](https://github.com/StyxWorks/hermes/commit/a5cc5557a6e080b01af129e63a351a9026d7b1fe))
* **render:** bound template rendering ([#187](https://github.com/StyxWorks/hermes/issues/187)) ([a0cfa56](https://github.com/StyxWorks/hermes/commit/a0cfa566b32514445380677acead988ee71cbdea))

## [0.7.1](https://github.com/StyxWorks/hermes/compare/v0.7.0...v0.7.1) (2026-12-23)


### Bug Fixes

* **transport:** keep request values out of error messages ([0658842](https://github.com/StyxWorks/hermes/commit/0658842c3882f02b8445439453181a239d068517))
* **transport:** keep request values out of error messages ([#182](https://github.com/StyxWorks/hermes/issues/182)) ([1784ecc](https://github.com/StyxWorks/hermes/commit/1784eccbbb006ca1e5456942e6c9a4d8e88bea6d))

## [0.7.0](https://github.com/StyxWorks/hermes/compare/v0.6.5...v0.7.0) (2026-12-23)


### Features

* **notifiarr:** add Notifiarr passthrough provider ([#178](https://github.com/StyxWorks/hermes/issues/178)) ([6835140](https://github.com/StyxWorks/hermes/commit/683514005bee823a4d9110220ee2703ea1aeb16e))
* **notifiarr:** add Notifiarr passthrough Sender ([6786a49](https://github.com/StyxWorks/hermes/commit/6786a494088b41a82e24e34a3e2d5ec4c4bb640e))
* **notifiarr:** register the provider ([33ddeaa](https://github.com/StyxWorks/hermes/commit/33ddeaa9588077fa31b15ffd0745b96f8c7a7db3))

## [0.6.5](https://github.com/StyxWorks/hermes/compare/v0.6.4...v0.6.5) (2026-12-23)


### Bug Fixes

* **transport:** escape destination URL paths only once ([e414378](https://github.com/StyxWorks/hermes/commit/e41437873f7a7c588b96c160019a22e589807ec8)), refs [#166](https://github.com/StyxWorks/hermes/issues/166)
* **transport:** escape destination URL paths only once ([#173](https://github.com/StyxWorks/hermes/issues/173)) ([d21a199](https://github.com/StyxWorks/hermes/commit/d21a1992779c74a6031119f882eae5c8a0665379))

## [0.6.4](https://github.com/StyxWorks/hermes/compare/v0.6.3...v0.6.4) (2026-12-23)


### Bug Fixes

* **deps:** update module github.com/kaptinlin/jsonschema to v0.9.15 ([cb71b75](https://github.com/StyxWorks/hermes/commit/cb71b75234813bafc8ae94947e14690e12672f3a))
* **deps:** update module github.com/kaptinlin/jsonschema to v0.9.15 ([#168](https://github.com/StyxWorks/hermes/issues/168)) ([0d62287](https://github.com/StyxWorks/hermes/commit/0d622875ea71a8afa24be1d186d9554bae48d731))
* **deps:** update module github.com/urfave/cli/v3 to v3.16.2 ([6cd2cbb](https://github.com/StyxWorks/hermes/commit/6cd2cbbb544aea16a277a7b1261ccf75a2a13d7e))
* **deps:** update module github.com/urfave/cli/v3 to v3.16.2 ([#169](https://github.com/StyxWorks/hermes/issues/169)) ([a1bdafa](https://github.com/StyxWorks/hermes/commit/a1bdafaedc68b711f9b8ca794a99fd30886c6531))
* **ntfy:** keep URL parameters and long links from losing a notification ([9e98dc2](https://github.com/StyxWorks/hermes/commit/9e98dc21dd05dd6e72b8d1b7b0a1ff7570afc9a5)), refs [#165](https://github.com/StyxWorks/hermes/issues/165)
* **ntfy:** publish JSON to the server root so title, priority and tags apply ([f270930](https://github.com/StyxWorks/hermes/commit/f2709305302d2621cf46b22f0e18d67de029a122)), refs [#165](https://github.com/StyxWorks/hermes/issues/165)
* **ntfy:** publish JSON to the server root so title, priority and tags apply ([#167](https://github.com/StyxWorks/hermes/issues/167)) ([f962234](https://github.com/StyxWorks/hermes/commit/f96223473aad6a37720c83aa38ac321592ea1731))

## [0.6.3](https://github.com/StyxWorks/hermes/compare/v0.6.2...v0.6.3) (2026-12-22)


### Bug Fixes

* **transport:** clearer redirect error, safe backoff at high attempt counts ([#153](https://github.com/StyxWorks/hermes/issues/153)) ([c1b3675](https://github.com/StyxWorks/hermes/commit/c1b3675fb9931642c8242d130d5b42867ee6847e))
* **transport:** keep retry backoff from overflowing at high attempt counts ([36220c5](https://github.com/StyxWorks/hermes/commit/36220c5cd13d79cf9db685c6294137d16dede098))
* **transport:** keep URL and host words out of the transport error reason ([74a2dc2](https://github.com/StyxWorks/hermes/commit/74a2dc2ae1c02ade7ae54e7fd5cd6d3f6f135a2c)), refs [#156](https://github.com/StyxWorks/hermes/issues/156)
* **transport:** keep URL and host words out of the transport error reason ([#158](https://github.com/StyxWorks/hermes/issues/158)) ([2ce6120](https://github.com/StyxWorks/hermes/commit/2ce6120b24668d1c5e7d1d4201f10bd06e814b27))
* **transport:** report a fixed reason for a rejected redirect ([71da712](https://github.com/StyxWorks/hermes/commit/71da71269e8c9a397d6dc4f8a0afab007eefecf9)), refs [#145](https://github.com/StyxWorks/hermes/issues/145)
* **transport:** report cancellation during a response body read ([112e2e1](https://github.com/StyxWorks/hermes/commit/112e2e179de754e1a3df2af53c4b8039cda248e9))
* **transport:** return a fixed error for an unparseable destination URL ([ee84f36](https://github.com/StyxWorks/hermes/commit/ee84f3690f26ff7f5e281c12d3154b3dec805bfc))
* **transport:** stop retry backoff when the context ends ([#138](https://github.com/StyxWorks/hermes/issues/138)) ([0b91d92](https://github.com/StyxWorks/hermes/commit/0b91d92bd5cf0bd680c2d3988da5fadbece7a49c))
* **transport:** stop retry backoff when the context ends ([#152](https://github.com/StyxWorks/hermes/issues/152)) ([20f3efb](https://github.com/StyxWorks/hermes/commit/20f3efb0e1fe6067a97bcd30e7175059f0f145de))
* **transport:** stop the default validator's DNS lookup when the context ends ([470c0b4](https://github.com/StyxWorks/hermes/commit/470c0b4fe776244c38e722e859afc9c0a5c2135d)), refs [#151](https://github.com/StyxWorks/hermes/issues/151)
* **transport:** stop the default validator's DNS lookup when the context ends ([#155](https://github.com/StyxWorks/hermes/issues/155)) ([160710e](https://github.com/StyxWorks/hermes/commit/160710e27c7fc97be7b7627d670e3daf27a827d4))
* **transport:** tidy two URL error cases ([#157](https://github.com/StyxWorks/hermes/issues/157)) ([84d3ef8](https://github.com/StyxWorks/hermes/commit/84d3ef8fd25610fa4cae8030b6a6ec81d4c71b89))
* **transport:** treat an unreadable redirect Location as a refused redirect ([ad812c4](https://github.com/StyxWorks/hermes/commit/ad812c426680e91db0c592866a05a6d78653a7dd))

## [0.6.2](https://github.com/StyxWorks/hermes/compare/v0.6.1...v0.6.2) (2026-12-22)


### Bug Fixes

* **transport:** compare redirect host names strictly, hop by hop ([8bba826](https://github.com/StyxWorks/hermes/commit/8bba8265cf817fde8d50e6f994a78daee7f70fe5))
* **transport:** refuse redirects that leave the original origin ([88aec2d](https://github.com/StyxWorks/hermes/commit/88aec2dbf75d256e659aa53a2c0b9573b369881c))
* **transport:** stop reporting redirected sends as delivered and restrict redirects ([#146](https://github.com/StyxWorks/hermes/issues/146)) ([6c20e7b](https://github.com/StyxWorks/hermes/commit/6c20e7b11c644cf1ea9098489f45357111f30bed))

## [0.6.1](https://github.com/StyxWorks/hermes/compare/v0.6.0...v0.6.1) (2026-12-22)


### Bug Fixes

* **apprise:** do not retry requests that may have been delivered ([#133](https://github.com/StyxWorks/hermes/issues/133)) ([877fc6f](https://github.com/StyxWorks/hermes/commit/877fc6f98b856cb9dea07bacb379025d65cec808))
* **apprise:** reject unexpected payload keys ([#132](https://github.com/StyxWorks/hermes/issues/132)) ([d2c42ee](https://github.com/StyxWorks/hermes/commit/d2c42ee26f711078a03de64b131834b2087fbde5))
* **apprise:** reject unexpected payload keys and stop unsafe retries ([#136](https://github.com/StyxWorks/hermes/issues/136)) ([a5bb960](https://github.com/StyxWorks/hermes/commit/a5bb9600c62a9451a035e8555f9cb48c33fd678d))
* **transport:** add Request.RetryOnlyIfUnsent ([3f152fd](https://github.com/StyxWorks/hermes/commit/3f152fd823099547ad92b787a95c0fe8c155180d))

## [0.6.0](https://github.com/StyxWorks/hermes/compare/v0.5.0...v0.6.0) (2026-12-21)


### Features

* **all:** include apprise in providers/all ([789d0da](https://github.com/StyxWorks/hermes/commit/789d0da8a14dd44cc8b923ec13e373d716cebce2))
* **apprise:** add Apprise-API forwarding provider ([#123](https://github.com/StyxWorks/hermes/issues/123)) ([5d40622](https://github.com/StyxWorks/hermes/commit/5d40622863245b54dc190b44061d941bd7719204))
* **apprise:** add Apprise-API forwarding Sender with Config, New and Send ([aa1d15e](https://github.com/StyxWorks/hermes/commit/aa1d15ea1303f3d0fdca255ff40ea34d8597aa74))
* **apprise:** register "apprise" in the provider registry ([3d6a6b2](https://github.com/StyxWorks/hermes/commit/3d6a6b2c91ad047505e67565a09d85895ec653e7))


### Bug Fixes

* **ci:** include docs/providers in workflow trigger paths ([e42621a](https://github.com/StyxWorks/hermes/commit/e42621aef32a9934e8f53697cf95faabd73f66dc))
* **deps:** update module github.com/go-viper/mapstructure/v2 to v2.6.0 ([54f051f](https://github.com/StyxWorks/hermes/commit/54f051f66463d251faeb168d993c45afe3ca5d0d))
* **deps:** update module github.com/go-viper/mapstructure/v2 to v2.6.0 ([#125](https://github.com/StyxWorks/hermes/issues/125)) ([45e5dcb](https://github.com/StyxWorks/hermes/commit/45e5dcba8788419b41073af18811e8895214b8bd))
* **deps:** update npm-non-major ([bd1893f](https://github.com/StyxWorks/hermes/commit/bd1893f2853b2d730ad52ab5d66fec8d36575459))
* **deps:** update npm-non-major ([#121](https://github.com/StyxWorks/hermes/issues/121)) ([f996608](https://github.com/StyxWorks/hermes/commit/f9966081665b35bcb288202c5afd7513af991402))

## [0.5.0](https://github.com/StyxWorks/hermes/compare/v0.4.0...v0.5.0) (2026-12-18)


### Features

* **all:** wire pinglet into providers/all ([c9e270d](https://github.com/StyxWorks/hermes/commit/c9e270d8be0d9311ead7a5565aac424dfa0e102e))
* **pinglet:** add Pinglet provider ([#117](https://github.com/StyxWorks/hermes/issues/117)) ([b72f05f](https://github.com/StyxWorks/hermes/commit/b72f05f489768fc67ee4183e7f208bb0cce14589))
* **pinglet:** add Pinglet provider Sender ([cece272](https://github.com/StyxWorks/hermes/commit/cece272a9f0001cd28c8d5c6d347c4a612c7423d))
* **pinglet:** register pinglet in the provider registry ([f497a5f](https://github.com/StyxWorks/hermes/commit/f497a5fab096d271f3be12fe35286364d06953c8))


### Bug Fixes

* **pinglet:** omit data from the detailed template when empty ([540b821](https://github.com/StyxWorks/hermes/commit/540b821d5ca616e67fe4f4498bf0cb69c9f0273b))
* **pinglet:** reject namespaces the transport would double-escape ([05b6b04](https://github.com/StyxWorks/hermes/commit/05b6b044ec9127fa5fdb42706b0c3d21ef336360))

## [0.4.0](https://github.com/StyxWorks/hermes/compare/v0.3.15...v0.4.0) (2026-12-17)


### Features

* move module to github.com/styxworks/hermes ([#107](https://github.com/StyxWorks/hermes/issues/107)) ([07f30f0](https://github.com/StyxWorks/hermes/commit/07f30f0ccb04d49ad82a87585dbf6ed40c4fd5fd))

## [0.3.15](https://github.com/StyxWorks/hermes/compare/v0.3.14...v0.3.15) (2026-12-17)


### Bug Fixes

* **deps:** update module github.com/charmbracelet/x/ansi to v0.12.1 ([557fab5](https://github.com/StyxWorks/hermes/commit/557fab5f5d5bbd8fe200fcc4381c3b7400556680))
* **deps:** update module github.com/charmbracelet/x/ansi to v0.12.1 ([#102](https://github.com/StyxWorks/hermes/issues/102)) ([50fce2a](https://github.com/StyxWorks/hermes/commit/50fce2ad7ea76e3969401f1c3a5d1614e6a27a25))

## [0.3.14](https://github.com/Wikid82/Hermes/compare/v0.3.13...v0.3.14) (2026-12-14)


### Bug Fixes

* **deps:** update module github.com/kaptinlin/jsonschema to v0.9.14 ([7d165dd](https://github.com/Wikid82/Hermes/commit/7d165dd6da0c1209fcd1099bf560b5011ed4bfe4))
* **deps:** update module github.com/kaptinlin/jsonschema to v0.9.14 ([#91](https://github.com/Wikid82/Hermes/issues/91)) ([b5c9258](https://github.com/Wikid82/Hermes/commit/b5c92584da3ca22a3f2412aa8e4a2dc4aa41f5a4))
* **deps:** update module github.com/mattn/go-runewidth to v0.0.33 ([8719ecf](https://github.com/Wikid82/Hermes/commit/8719ecf24df597d8855711e13d6fc6d88368467f))
* **deps:** update module github.com/mattn/go-runewidth to v0.0.33 ([#93](https://github.com/Wikid82/Hermes/issues/93)) ([54224d0](https://github.com/Wikid82/Hermes/commit/54224d0a69adfb350b37c67c42accf760ee84ef1))
* **deps:** update module github.com/urfave/cli/v3 to v3.15.0 ([f2fcb2e](https://github.com/Wikid82/Hermes/commit/f2fcb2ef988beee045bd9eff5bdeb78a4dc51cc1))
* **deps:** update module github.com/urfave/cli/v3 to v3.15.0 ([#94](https://github.com/Wikid82/Hermes/issues/94)) ([c6fd830](https://github.com/Wikid82/Hermes/commit/c6fd830b8e68b3fe21e2c381a0b2b0cbfd471428))
* **deps:** update module github.com/urfave/cli/v3 to v3.15.1 ([f62a881](https://github.com/Wikid82/Hermes/commit/f62a881663c2c5d19fb97e09edb16bdee829680d))
* **deps:** update module github.com/urfave/cli/v3 to v3.15.1 ([#95](https://github.com/Wikid82/Hermes/issues/95)) ([6f738b3](https://github.com/Wikid82/Hermes/commit/6f738b3589cb3ca1a0203fd011c7ff510b07068e))
* **deps:** update module github.com/urfave/cli/v3 to v3.15.2 ([4ecf3d1](https://github.com/Wikid82/Hermes/commit/4ecf3d1777ed79a25704e281194f6da16693193d))
* **deps:** update module github.com/urfave/cli/v3 to v3.15.2 ([#96](https://github.com/Wikid82/Hermes/issues/96)) ([4ace306](https://github.com/Wikid82/Hermes/commit/4ace3061d2410d956e64e42352216a72a6ebe0d7))

## [0.3.13](https://github.com/Wikid82/Hermes/compare/v0.3.12...v0.3.13) (2026-12-10)


### Bug Fixes

* **deps:** disable dependency dashboard approval ([d2d3f47](https://github.com/Wikid82/Hermes/commit/d2d3f47cd9707102d43580b60bb626d84ad88c06))

## [0.3.12](https://github.com/Wikid82/Hermes/compare/v0.3.11...v0.3.12) (2026-12-07)


### Bug Fixes

* **ci:** update step-security/harden-runner to version 2.24.0 ([2ffdd6d](https://github.com/Wikid82/Hermes/commit/2ffdd6d436026d30bfa0543e3012e359879e554e))
* **deps:** update evilmartians/lefthook to version 2.3.0 ([fb4d585](https://github.com/Wikid82/Hermes/commit/fb4d58595f8d25ea4c5c98c81b4036d82099a24c))
* **deps:** update evilmartians/lefthook to version 2.3.1 ([8b2aa8b](https://github.com/Wikid82/Hermes/commit/8b2aa8bbb43833378fa353d0188f252dc1e7845e))
* **deps:** update kaptinlin/jsonschema to version 0.9.11 and add update script ([f632873](https://github.com/Wikid82/Hermes/commit/f632873a714285fba34caea96aa063a76fd4419d))
* **deps:** update kaptinlin/jsonschema to version 0.9.12 ([4c51943](https://github.com/Wikid82/Hermes/commit/4c51943b2a4d1922feb3fa3f1b29a46382ebac7d))
* **deps:** update spf13/afero to version 1.16.0 and add update script ([9dd64f3](https://github.com/Wikid82/Hermes/commit/9dd64f37c8fe433c5c1979a02982906cca6967d5))
* **deps:** update spf13/afero to version 1.16.1 ([26f84ff](https://github.com/Wikid82/Hermes/commit/26f84ffad6375e9f744202415b837bc5f7710cd8))
* **deps:** update zensical to version 0.1.5 ([1bf5672](https://github.com/Wikid82/Hermes/commit/1bf56722e38dd5bc0465db9baf7befc595ceb1c0))

## [0.3.11](https://github.com/Wikid82/Hermes/compare/v0.3.10...v0.3.11) (2026-11-30)


### Bug Fixes

* **deps:** update charmbracelet/x/ansi to v0.12.0 ([0efbaea](https://github.com/Wikid82/Hermes/commit/0efbaeabcec782e0dba578f183c5a46438b19cca))
* **deps:** update CodeQL action versions to v4.39.5 ([7cda7fa](https://github.com/Wikid82/Hermes/commit/7cda7faafc94c79fdd2aa1e758d2716c861c9bcd))
* **deps:** update lefthook to v2.2.3 and add script for managing Go modules ([745cd4d](https://github.com/Wikid82/Hermes/commit/745cd4d78726d510eb0c93210a87728fd559319a))
* **deps:** update lefthook to version 2.2.4 ([9a69938](https://github.com/Wikid82/Hermes/commit/9a69938a6ca9ac34c10fcb41feeedc05228057f3))
* **deps:** update zensical to version 0.1.4 in requirements.txt ([adbe367](https://github.com/Wikid82/Hermes/commit/adbe36787067f829cef1d425608d71cd72190789))

## [0.3.10](https://github.com/Wikid82/Hermes/compare/v0.3.9...v0.3.10) (2026-11-23)


### Bug Fixes

* **ci:** update Go setup action to version 7.1.0 ([8f24bad](https://github.com/Wikid82/Hermes/commit/8f24bad232521f9bd6d0911ae2ac5a8ee18e4cb6))
* **deps:** update charmbracelet/x/ansi to v0.11.10 and add x-ansi.sh script for module updates ([69de7c3](https://github.com/Wikid82/Hermes/commit/69de7c3af41c966b6786a19f4f2ef4c95318dd14))
* **deps:** update github.com/bmatcuk/doublestar to v4.10.5 and add update script ([7b3aeb0](https://github.com/Wikid82/Hermes/commit/7b3aeb0a93939ce4335ffdef5b04c7eed9c4dbad))
* **deps:** update github.com/bmatcuk/doublestar to v4.10.7 ([35e8462](https://github.com/Wikid82/Hermes/commit/35e8462d10ca7303c27f82f98c6dcae54117f73d))
* **deps:** update github/codeql-action to v4.39.4 ([adfbea7](https://github.com/Wikid82/Hermes/commit/adfbea7d9f5334476b7cad995c075c36818c635b))
* **deps:** update golang.org/x/net to v0.63.0 and add x-net.sh script for module updates ([455d096](https://github.com/Wikid82/Hermes/commit/455d0965885d27c859ebdd9e0c05a85e8bef7fcc))
* **deps:** update zensical to version 0.1.3 ([2be74a4](https://github.com/Wikid82/Hermes/commit/2be74a4ac0bc8ccfd3025ef2e761b129155210e2))
* **docs:** update zensical version to 0.1.2 ([18834b2](https://github.com/Wikid82/Hermes/commit/18834b2e1577398a01ed818136cd0d61fb0d42ad))

## [0.3.9](https://github.com/Wikid82/Hermes/compare/v0.3.8...v0.3.9) (2026-11-16)


### Bug Fixes

* **deps:** update dependencyDashboard configuration to enable option ([23250c0](https://github.com/Wikid82/Hermes/commit/23250c00bc70eb43f5ce920c61aab241e9c51e1b))

## [0.3.8](https://github.com/Wikid82/Hermes/compare/v0.3.7...v0.3.8) (2026-11-16)


### Bug Fixes

* **deps:** update charm.land/lipgloss to v2.1.0 and add script for managing Go module dependencies ([3321c4f](https://github.com/Wikid82/Hermes/commit/3321c4f635cb8814d8ca905e0f9f0a635cdde190))
* **deps:** update charm.land/lipgloss to v2.1.1 ([89b11d8](https://github.com/Wikid82/Hermes/commit/89b11d85451c99844332e3c643cd7cf9e6071559))
* **deps:** update golang.org/x/mod to v0.43.0 and add x-mod.sh script for managing Go module dependencies ([7e8cb48](https://github.com/Wikid82/Hermes/commit/7e8cb48338f389d7c091e158907365fc77a25efb))
* **deps:** update golang.org/x/sync to v0.25.0 and add x-sync.sh script for managing Go module dependencies ([df20a0a](https://github.com/Wikid82/Hermes/commit/df20a0ac45ea5a61e1065fcba597a8b1f655f0de))
* **deps:** update golang.org/x/term to v0.48.0 and add x-term.sh script for managing Go module dependencies ([eaf6ef7](https://github.com/Wikid82/Hermes/commit/eaf6ef73427f206fba51a8bffda2da02d1e8486e))
* **deps:** update golang.org/x/text to v0.44.0 and add x-text.sh script for managing Go module dependencies ([4f1fd44](https://github.com/Wikid82/Hermes/commit/4f1fd44df61d8ecc50c56a8273e535c9dc206e70))
* **deps:** update tidwall/jsonc to v0.3.4 and add script for managing Go module updates ([332fdfc](https://github.com/Wikid82/Hermes/commit/332fdfc857ef1b4c5de4020ba54f0986d711c33e))
* **deps:** update zensical to version 0.1.1 in requirements.txt ([de35487](https://github.com/Wikid82/Hermes/commit/de35487dec28302d11dbc6a0daa6afb41b28d342))
* **go:** update Go version to 1.27.4 in go.mod ([b380019](https://github.com/Wikid82/Hermes/commit/b380019063dbb7922176b6a77eb1360ddbb4443a))

## [0.3.7](https://github.com/Wikid82/Hermes/compare/v0.3.6...v0.3.7) (2026-11-08)


### Bug Fixes

* **ci:** bump step-security/harden-runner to v2.22.4 ([3e234c2](https://github.com/Wikid82/Hermes/commit/3e234c2eb3b8e5dfe24ab0f235bd1689869ee303))
* **ci:** update CodeQL action versions to v4.39.3 ([31902d8](https://github.com/Wikid82/Hermes/commit/31902d8d6e1619887bba86a05872b0b1e7705e4b))
* **deps:** update zensical to v0.1.0 and add zensicle script for version management ([b8e0ca1](https://github.com/Wikid82/Hermes/commit/b8e0ca11fe50d45c01f3ef7a3d02bb08b6ad8d81))
* update github.com/xo/terminfo to v1.3.1 ([f5e73b8](https://github.com/Wikid82/Hermes/commit/f5e73b8aa2cab5099f0e0e5df3165d729a01b93a))

## [0.3.6](https://github.com/Wikid82/Hermes/compare/v0.3.5...v0.3.6) (2026-11-02)


### Bug Fixes

* **deps:** update go.yaml.in/yaml dependency to v3.0.6 ([e000e4a](https://github.com/Wikid82/Hermes/commit/e000e4a3586e7310602b9a798d53cf81d4ab41c1))

## [0.3.5](https://github.com/Wikid82/Hermes/compare/v0.3.4...v0.3.5) (2026-10-30)


### Bug Fixes

* rename package from 'hermes' to 'Hermes' ([76ec1e2](https://github.com/Wikid82/Hermes/commit/76ec1e2691f0981572435111d7ba856e0de90c71))

## [0.3.4](https://github.com/Wikid82/Hermes/compare/v0.3.3...v0.3.4) (2026-10-30)


### Bug Fixes

* **deps:** update golang.org/x/net to v0.62.0 ([3e22b71](https://github.com/Wikid82/Hermes/commit/3e22b7152e1d0f8ea17c42d1bbd9ea40c9427756))
* rename go_notify_yourself to hermes across the codebase ([7a535af](https://github.com/Wikid82/Hermes/commit/7a535af7e7370df69e6d333ca8d102dddc30b2aa))

## [0.3.3](https://github.com/Wikid82/hermes/compare/v0.3.2...v0.3.3) (2026-10-26)


### Bug Fixes

* **deps:** update charmbracelet/ultraviolet ([c70fe3b](https://github.com/Wikid82/Hermes/commit/c70fe3b977fb840a53d64103f2ca1eb0e17fd24c))
* **deps:** update github.com/bmatcuk/doublestar to v4.10.4 ([00b3c31](https://github.com/Wikid82/Hermes/commit/00b3c31a859b845a8654cfb15fbac6b086814752))
* **go.mod:** update Go version to 1.27.3 ([696b2b1](https://github.com/Wikid82/Hermes/commit/696b2b1a12e610c0617b7d649c7cbc482d14019b))

## [0.3.2](https://github.com/Wikid82/Hermes/compare/v0.3.1...v0.3.2) (2026-10-19)


### Bug Fixes

* **deps:** update doublestar to v4.10.3 and staticcheck to master ([1509cae](https://github.com/Wikid82/Hermes/commit/1509caee3892e834fb2b7ffd3be4f2b027dc941b))
* **deps:** update gabriel-vasile/mimetype to v1.4.16 ([f7074d2](https://github.com/Wikid82/Hermes/commit/f7074d2416f557095f24ad83da03fa122252d710))
* **deps:** update Go version to 1.27.2 and bump dependencies ([cf7a730](https://github.com/Wikid82/Hermes/commit/cf7a7308d52cbe0bec93e1aa20e1b0617dfdf721))
* **deps:** update koanf to v2.4.0 ([15c3972](https://github.com/Wikid82/Hermes/commit/15c39728409c85b7a89e10b77fbd084badd5b0e4))
* **deps:** update koanf to v2.4.1 ([d05ac8c](https://github.com/Wikid82/Hermes/commit/d05ac8ce5b393efde83f34f8f85d43fbf4e32d69))
* **deps:** update lefthook to v2.2.2 ([a768215](https://github.com/Wikid82/Hermes/commit/a768215746cebf4eeaf80d771bbda9a903401a6f))

## [0.3.1](https://github.com/Wikid82/Hermes/compare/v0.3.0...v0.3.1) (2026-10-05)


### Bug Fixes

* **deps:** update lefthook to v2.1.15 and remove old version ([a62e86b](https://github.com/Wikid82/Hermes/commit/a62e86b638a38755fc781dc033ccf13f73b0187c))
* update propagation logic to check for file-level differences instead of commit count ([9130f77](https://github.com/Wikid82/Hermes/commit/9130f7734089f858ed18352b842f7d427bd5f088))

## [0.3.0](https://github.com/Wikid82/Hermes/compare/v0.2.3...v0.3.0) (2026-09-14)


### Features

* add Charon-style agent pipeline and lefthook pre-commit gate ([447cc61](https://github.com/Wikid82/Hermes/commit/447cc613d2a8ddc0171da4a487abea4e932565c0))
* **regconfig:** add IntField helper ([1205a98](https://github.com/Wikid82/Hermes/commit/1205a98e2e85e089edb08063e543bb3793806379))
* **transport:** allow Content-Encoding/TTL/Urgency/Topic outbound headers ([99549d1](https://github.com/Wikid82/Hermes/commit/99549d17b7e03e28d2e7fbe25c84d5ff75f30db0))
* **webpush:** add Config/Client/New/Send ([87bb57a](https://github.com/Wikid82/Hermes/commit/87bb57ac1309b13b02b82710f7594bb534706172))
* **webpush:** add RFC 8291 aes128gcm payload encryption ([a2159c2](https://github.com/Wikid82/Hermes/commit/a2159c2167015c68cf74358edb065e55903799b8))
* **webpush:** add VAPID JWT signing (RFC 8292) and GenerateVAPIDKeyPair ([bf6bd65](https://github.com/Wikid82/Hermes/commit/bf6bd6574f68fb52629039490a40a77f5db9e3c2))
* **webpush:** add Web Push (VAPID) provider ([#30](https://github.com/Wikid82/Hermes/issues/30)) ([9411a45](https://github.com/Wikid82/Hermes/commit/9411a45a74fb6923b1e6d1fdfc880227311725f4))
* **webpush:** register provider and wire into providers/all ([3b4d574](https://github.com/Wikid82/Hermes/commit/3b4d57484d54f07b00a26735d9f63899554740fd))


### Bug Fixes

* **webpush:** don't echo raw endpoint in VAPID audience-parse error ([8f71f4b](https://github.com/Wikid82/Hermes/commit/8f71f4b256ec803a4128a21e4b235dc69e214c33))

## [0.2.3](https://github.com/Wikid82/Hermes/compare/v0.2.2...v0.2.3) (2026-09-14)


### Bug Fixes

* trigger CI on development instead of blocking promotion ([18bb144](https://github.com/Wikid82/Hermes/commit/18bb144d8fe2564196e6a950390d8ee882f86616))

## [0.2.2](https://github.com/Wikid82/Hermes/compare/v0.2.1...v0.2.2) (2026-09-10)


### Bug Fixes

* always reinstall staticcheck/govulncheck after toolchain bump ([937d855](https://github.com/Wikid82/Hermes/commit/937d8556e03e91cb5694c7ee7daa00df8d9e25ef))
* **ci:** drop broken CodeQL extraction-failure detector, note gap plainly ([905bbb6](https://github.com/Wikid82/Hermes/commit/905bbb669766d64cdf8f7b522b0ce78b288a3225))
* **ci:** repair CodeQL workflow for this repo's flat Go layout ([210cb5d](https://github.com/Wikid82/Hermes/commit/210cb5d25b98e6cc97fe6bac5d63547b86506df6))

## [0.2.1](https://github.com/Wikid82/Hermes/compare/v0.2.0...v0.2.1) (2026-08-17)


### Bug Fixes

* **release:** use go release-type for release-please ([8c6636b](https://github.com/Wikid82/Hermes/commit/8c6636b03c6aa1be50b2a2535d10379e90cc98ec))

## [Unreleased]

## [0.2.0] - 2026-08-17

Self-registering provider factory registry, matching the `database/sql`
driver idiom:

- `notify.Register`, `notify.New`, `notify.RegisteredTypes` (`factory.go`):
  a thread-safe, name-keyed factory registry at the module root. `Register`
  panics on a nil factory or duplicate name (programmer error, caught at
  `init()` time); `New` returns an error — never panics — for an
  unregistered provider type.
- All eight existing provider packages (`discord`, `slack`, `gotify`,
  `pushover`, `ntfy`, `telegram`, `webhook`, `email`) now self-register via
  `init()` in a new `register.go`, adapting a generic `map[string]any`
  config into each package's typed `Config`. `email`'s factory takes its
  non-serializable `Mailer`/`TemplateRenderer`/`TemplateName` values
  directly out of the map rather than JSON-decoding them.
- `providers/all`: a new blank-import bundle package
  (`import _ ".../providers/all"`) that registers all eight built-in
  providers in one line, for consumers wanting zero-touch discovery.
- `ARCHITECTURE.md` (new), a new README "Provider registry" section, and
  `docs/INTEGRATION.md` (new): documentation for adding a provider to the
  registry and for integrating this module into another project.

**Behavior change, not just an addition**: importing any provider package
now has an `init()`-time side effect (registering into the global
`notify` registry) it didn't have before, and two packages registering the
same provider name in one binary now panics at startup. No existing
exported signature (`Config`, `New(cfg, w)`, `Send`) changed — this is why
the bump is `v0.2.0`, a minor rather than a patch release, despite being
purely additive at the Go-API level.

## [0.1.0] - 2026-08-14

Initial extraction of the notification delivery engine into a standalone
module:

- `transport.Wrapper`: SSRF-safe outbound HTTP dispatch with retry/backoff,
  redirect re-validation, response-size caps, and a conservative built-in
  default `URLValidator`.
- `notify.Message` / `notify.Sender`: the generic, provider-agnostic
  notification API.
- Seven HTTP provider packages: `providers/discord`, `providers/slack`,
  `providers/gotify`, `providers/pushover`, `providers/ntfy`,
  `providers/telegram`, `providers/webhook`.
- `providers/email`: `Mailer`/`TemplateRenderer` interfaces with one
  neutral, unbranded built-in HTML template.
