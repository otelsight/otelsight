# Changelog

## [0.2.1](https://github.com/otelsight/otelsight/compare/v0.2.0...v0.2.1) (2026-12-19)


### Bug Fixes

* **deps:** bump the go group with 3 updates ([#61](https://github.com/otelsight/otelsight/issues/61)) ([03fbd8d](https://github.com/otelsight/otelsight/commit/03fbd8db10941eb93c12368b7ff9418f515126df))

## [0.2.0](https://github.com/otelsight/otelsight/compare/v0.1.4...v0.2.0) (2026-12-16)


### Features

* Collector v0.167.0 ([#59](https://github.com/otelsight/otelsight/issues/59)) ([b046d6b](https://github.com/otelsight/otelsight/commit/b046d6b2b0cc3822cbdfd505e30cc97d04a148ae))


### Bug Fixes

* **deps:** bump Go to 1.26.12 and golang.org/x/net to v0.64.0 ([#56](https://github.com/otelsight/otelsight/issues/56)) ([9fa40ce](https://github.com/otelsight/otelsight/commit/9fa40ce9094b08fc792e0a68e2c9cc303274bf68))
* **upgrade:** resolve Collector modules that moved to v1 on the release commit ([#58](https://github.com/otelsight/otelsight/issues/58)) ([c58d57e](https://github.com/otelsight/otelsight/commit/c58d57ec255a31e8339ac58499a02910f48b438c))

## [0.1.4](https://github.com/otelsight/otelsight/compare/v0.1.3...v0.1.4) (2026-12-07)


### Performance Improvements

* **diff:** read which conditions are new from the configs instead of replaying base ([#49](https://github.com/otelsight/otelsight/issues/49)) ([cbe1959](https://github.com/otelsight/otelsight/commit/cbe195950ee602d90a95685bab923c2d976bb109))
* **fixture:** walk a fixture for null entries only when it has one ([#50](https://github.com/otelsight/otelsight/issues/50)) ([157cd4e](https://github.com/otelsight/otelsight/commit/157cd4ec854fe8ac5541fd73e0c5e96e9c1ba2d7))

## [0.1.3](https://github.com/otelsight/otelsight/compare/v0.1.2...v0.1.3) (2026-12-07)


### Bug Fixes

* **action:** download the action's own release by default, not the latest ([#30](https://github.com/otelsight/otelsight/issues/30)) ([145d683](https://github.com/otelsight/otelsight/commit/145d683b927234316a0b780c539a4b932c7c7126))
* **action:** say to fetch the base commit when the checkout lacks it ([#44](https://github.com/otelsight/otelsight/issues/44)) ([82a810b](https://github.com/otelsight/otelsight/commit/82a810bc6a6c3692bb012bce3982c7cc7837fe35))
* **action:** skip the comment on fork pull requests instead of failing the job ([#43](https://github.com/otelsight/otelsight/issues/43)) ([a305542](https://github.com/otelsight/otelsight/commit/a305542d465d681e61c4d177c425857cc30ae0e7))
* **action:** trim test-files on both sides and take a version without its v ([#48](https://github.com/otelsight/otelsight/issues/48)) ([b750990](https://github.com/otelsight/otelsight/commit/b750990b357815f73185abfefdcda24d09c112e8))
* **capture:** stop redacting token counts as secrets ([#27](https://github.com/otelsight/otelsight/issues/27)) ([f0a8fa6](https://github.com/otelsight/otelsight/commit/f0a8fa6988a317321ca1c238eed41663af3e07c9))
* **comment:** cut a report longer than the platform's comment limit instead of failing ([#31](https://github.com/otelsight/otelsight/issues/31)) ([cc749b8](https://github.com/otelsight/otelsight/commit/cc749b8ff8c07bf707f5ec8f8a31c88906043a66))
* **config:** fail on exporters a pipeline references but no section defines ([#23](https://github.com/otelsight/otelsight/issues/23)) ([12fa8a4](https://github.com/otelsight/otelsight/commit/12fa8a459f10448467893b7fcc8db8a1a325c528))
* **config:** make configs that share a name in one file selectable ([#35](https://github.com/otelsight/otelsight/issues/35)) ([bb41bee](https://github.com/otelsight/otelsight/commit/bb41bee92c91b1d6392502f6bc2c8259b4f450fc))
* **config:** reject expect blocks that check nothing and impossible counts ([#36](https://github.com/otelsight/otelsight/issues/36)) ([d9a2ea8](https://github.com/otelsight/otelsight/commit/d9a2ea89e8e867313e9b8f3ed17cd56331bb6127))
* **config:** reject pipeline and component values of the wrong type ([#22](https://github.com/otelsight/otelsight/issues/22)) ([8dd1eca](https://github.com/otelsight/otelsight/commit/8dd1ecad815d2ce2b10279c5adcf8b75661e65b7))
* **config:** report a v1alpha1 spec.config that is not YAML instead of finding no config ([#47](https://github.com/otelsight/otelsight/issues/47)) ([4624ef0](https://github.com/otelsight/otelsight/commit/4624ef09ce1ae1a8e8e3d110c631cf511b388eb4))
* **diff:** attribute rules skip added and removed pipelines, cardinality explains new ones ([#34](https://github.com/otelsight/otelsight/issues/34)) ([b87875a](https://github.com/otelsight/otelsight/commit/b87875a073a9aca2d59fa4b07fe0cc8b9968d77b))
* **diff:** read untracked includes of the base config from the working tree ([#33](https://github.com/otelsight/otelsight/issues/33)) ([d59c2eb](https://github.com/otelsight/otelsight/commit/d59c2eb8d20d542d74e57b0060754cc4177fa28c))
* **diff:** reject NaN, infinite and negative prices, volumes and thresholds ([#25](https://github.com/otelsight/otelsight/issues/25)) ([457d33b](https://github.com/otelsight/otelsight/commit/457d33b03d7d5370b804cdcdbaf98a91d1aba8bd))
* **engine:** skip the signal pairs a shared connector does not support ([#21](https://github.com/otelsight/otelsight/issues/21)) ([0e04663](https://github.com/otelsight/otelsight/commit/0e046636ff2519e72b40e38aa3134dd6fe01fb0b))
* **fixture:** keep compact resources apart when only a value's type differs ([#40](https://github.com/otelsight/otelsight/issues/40)) ([5dec361](https://github.com/otelsight/otelsight/commit/5dec361bf4f363c61d484af1477fb006c6e83c95))
* **fixture:** put a compact metric's attributes on every point, not only the value ([#39](https://github.com/otelsight/otelsight/issues/39)) ([6509b3d](https://github.com/otelsight/otelsight/commit/6509b3d09d16c02c0d134cdb5f13956b92ac646b))
* **fixture:** put a compact span in its parent's trace ([#41](https://github.com/otelsight/otelsight/issues/41)) ([fb8d78f](https://github.com/otelsight/otelsight/commit/fb8d78fe7b2ca2c6f6a72dc454903c162c970966))
* **fixture:** read fixtures saved with a UTF-8 byte order mark ([#46](https://github.com/otelsight/otelsight/issues/46)) ([971257a](https://github.com/otelsight/otelsight/commit/971257a3c46b910ddb3e2f2d2fb696b4426f783b))
* **fixture:** reject null entries in OTLP lists instead of panicking ([#32](https://github.com/otelsight/otelsight/issues/32)) ([82a8b75](https://github.com/otelsight/otelsight/commit/82a8b752bc0f92f497b6d29c5d518ef3df450330))
* **gitlab:** diff merged-results pipelines against the target's tip, not the merge-base ([#45](https://github.com/otelsight/otelsight/issues/45)) ([942013c](https://github.com/otelsight/otelsight/commit/942013cc561e9844d2b4322cac90dbbc99d16928))
* **gitlab:** download the include's own release, bumped by release-please ([#28](https://github.com/otelsight/otelsight/issues/28)) ([a79631d](https://github.com/otelsight/otelsight/commit/a79631dbf2518216f8504abbc012a6490f2a54e5))
* **gitlab:** skip the merge request note for forks without GITLAB_TOKEN ([#29](https://github.com/otelsight/otelsight/issues/29)) ([e3721b6](https://github.com/otelsight/otelsight/commit/e3721b6756462bd02bdc058832431ea02db0ba4b))
* **lint:** see what earlier statements of a transform set before calling a condition dead ([#42](https://github.com/otelsight/otelsight/issues/42)) ([4d166ab](https://github.com/otelsight/otelsight/commit/4d166ab29db76878f00c62a445d9fabe55d8dea0))
* **mcp:** pass the test file after -- so it is never read as a flag ([#26](https://github.com/otelsight/otelsight/issues/26)) ([9cbd8d3](https://github.com/otelsight/otelsight/commit/9cbd8d386d1c118f83202cef8a34d97309be2449))
* **report:** fence command output so backticks in it cannot end the code block ([#37](https://github.com/otelsight/otelsight/issues/37)) ([a6b01ff](https://github.com/otelsight/otelsight/commit/a6b01ff4e2d6a0424fe6f8b381a2ad189ccebb22))
* **report:** read the settings file's diff section for the diff flags ([#20](https://github.com/otelsight/otelsight/issues/20)) ([56175d5](https://github.com/otelsight/otelsight/commit/56175d582d099b66fc86d74d9e6efe5c85385683))
* **report:** scan only the fixtures for PII and tell a scan error from PII ([#19](https://github.com/otelsight/otelsight/issues/19)) ([41d1cb1](https://github.com/otelsight/otelsight/commit/41d1cb1e884d16a587a104e4fb676b560a99786f))
* **settings:** a command section no longer sets the flag of the same name ([#17](https://github.com/otelsight/otelsight/issues/17)) ([37ce139](https://github.com/otelsight/otelsight/commit/37ce1391d56f1f997fa3f31c68e945acdd69d195))
* **settings:** an empty value or list sets nothing instead of crashing ([#24](https://github.com/otelsight/otelsight/issues/24)) ([3806628](https://github.com/otelsight/otelsight/commit/38066288b74bc3e8b62dcaf103d59c74f9891db6))
* **settings:** resolve comment --path and diff --json-out against the settings file ([#38](https://github.com/otelsight/otelsight/issues/38)) ([20717b7](https://github.com/otelsight/otelsight/commit/20717b78af4e6e1ed04203b4e6a7c0f97f65cc2e))

## [0.1.2](https://github.com/otelsight/otelsight/compare/v0.1.1...v0.1.2) (2026-12-05)


### Bug Fixes

* **upgrade:** build against contrib-only Collector patch releases ([#13](https://github.com/otelsight/otelsight/issues/13)) ([548bf80](https://github.com/otelsight/otelsight/commit/548bf80e192ab3e2e0ae7239e610b88aa564883c))

## [0.1.1](https://github.com/otelsight/otelsight/compare/v0.1.0...v0.1.1) (2026-12-05)


### Bug Fixes

* **release:** publish the Homebrew cask ([#11](https://github.com/otelsight/otelsight/issues/11)) ([aa4034d](https://github.com/otelsight/otelsight/commit/aa4034d987f240289e30b09333df497b6f6d4d0b))

## 0.1.0 (2026-12-05)


### Features

* initial commit ([a8a832f](https://github.com/otelsight/otelsight/commit/a8a832fee1c93e405576d7bfd690d2da44ab8734))
