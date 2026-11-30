<p align="center">
  <img src="frontend/public/brand/logo-mark.png" alt="xtv" width="96">
</p>

<h1 align="center">xtv</h1>

<p align="center">
  An open-source AI video studio for your desktop · script → storyboard → character &amp; scene art → video → final cut, all on one node canvas
</p>

<p align="center">
  <a href="https://github.com/li904338203/tabtv/releases/latest"><img src="https://img.shields.io/github/v/release/li904338203/tabtv?label=download&color=6d4aff" alt="Latest release"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-Apache--2.0-blue" alt="Apache-2.0"></a>
  <img src="https://img.shields.io/badge/platform-macOS%20%7C%20Windows%20%7C%20Linux-lightgrey" alt="macOS | Windows | Linux">
  <a href="https://github.com/li904338203/tabtv/actions/workflows/ci.yml"><img src="https://github.com/li904338203/tabtv/actions/workflows/ci.yml/badge.svg" alt="CI"></a>
</p>

<p align="center">
  <a href="README.md">中文</a> · <b>English</b>
</p>

xtv connects text, image, video and audio nodes on a canvas and drives the models **you** configure, taking a story all the way from script to finished film.

<p align="center">
  <img src="assets/screenshots/canvas.jpg" alt="xtv node canvas: a creative brief, character and scene images wired into a reference-to-video node" width="100%">
</p>

- **Local-first**: one window, one process; the database and all media live on your machine. It only goes online to call your models and check for updates.
- **No account**: no sign-up, no credits, no pricing — you pay the model providers directly.
- **Bring your own keys**: enter each provider's API key in Settings; keys stay in the local database.

## Features

- **Node canvas**: wire text / image / video / audio nodes freely and run the whole graph in one click (parallel where possible, unchanged results are reused).
- **Agent**: plan and generate through conversation, including a marketing mode (product library, characters, batch variants).
- **Script storyboards**: script → shots → character / scene / prop sheets → per-shot prompts → batch images and videos.
- **Timeline &amp; rendering**: trim, transitions, subtitles, auto-assembly from storyboards; renders locally with the bundled ffmpeg (hardware H.264 encoders first).
- **Smart cut &amp; 3D director**: automatic rough cuts; pose mannequins and set camera angles in 3D.
- **Image tools**: character sheets, relighting, upscaling, multi-angle, inpainting, background removal, grid splitting and more.
- **Project export / import**: pack a project as a zip and restore it on another machine (no keys inside).
- **Model config export / import**: Settings → Models &amp; Providers → *Export / Import config* (导出配置 / 导入配置) moves providers, models, bindings, parameters and relay storage to another machine (the file contains your keys in plain text — keep it between your own devices).
- **Auto update**: in-app download and install (Windows). ⚠️ Disabled by default in this fork — builds without an injected update feed never phone home; see *Download & install*.

## Screenshots

| Create with AI | Marketing agent |
| --- | --- |
| <img src="assets/screenshots/create.jpg" alt="Create: describe the video you want; the agent plans and generates" width="100%"> | <img src="assets/screenshots/marketing-agent.jpg" alt="Marketing agent: pick product, character, creative and hook, then generate promo videos in batches" width="100%"> |
| **Node canvas (light)** | **Models &amp; providers: paste a key and go** |
| <img src="assets/screenshots/canvas-light.jpg" alt="Node canvas, light theme" width="100%"> | <img src="assets/screenshots/settings-models.jpg" alt="Settings: built-in OpenAI, Anthropic, Kling, Volcengine Ark and more" width="100%"> |

*The UI is currently in Chinese; an i18n framework is planned.*

## Download &amp; install

> ⚠️ **This repository is the Taihang fork of [tabtv](https://github.com/li904338203/tabtv)** (paid gate, review council, workbench, output QC and more — see `taihang/PATCHES.md`).
> The upstream [Releases](https://github.com/li904338203/tabtv/releases) page ships upstream builds that **do not include any fork feature** — do not use them as downloads for this branch.
> The fork has no public release repository yet: build from source (below). In-app update is therefore disabled by default; once you have your own release repository, inject it at build time with `-ldflags "-X github.com/li904338203/xtv/app/updater.DefaultFeed=<releases latest URL>"`.

Self-built installers are **not code-signed**: on the Windows SmartScreen prompt click **More info → Run anyway**. WebView2 ships with Windows 11; on Windows 10 the installer guides you if it is missing.

## First run: set up a model

1. Open **Settings → Models &amp; Providers** (设置 → 模型与厂商) in the left sidebar.
2. Under **Templates** (模板), pick a provider, paste your API key → **Test connection** (测试连接) → **Enable** (启用). Template URLs are the providers' official endpoints; everything starts disabled.
3. Go back to the canvas and generate.

Built-in templates: OpenAI (GPT, GPT Image), Anthropic (Claude), Kling, Volcengine Ark (Seedance), Volcengine speech recognition &amp; MediaKit, xAI (Grok video), ElevenLabs (music).

**Using your own gateway / relay**: add a provider (gateway URL and key) under **Providers** (厂商), then add a model under **Models** (模型) and pick its API protocol — the request paths are filled in for you. Turn on **Enabled** when creating it and the app binds sensible default operations and input rules from the built-in templates; for existing models use **Recommended setup** (一键推荐配置) in *Operations &amp; parameters* (操作与参数).

| API protocol | Used for |
| --- | --- |
| OpenAI Chat / Anthropic Messages | text, agent reasoning, storyboards and prompts |
| OpenAI Images | text-to-image, image-to-image, asset sheets |
| OpenAI Video (`/v1/videos`) | services compatible with the OpenAI video API: text / image / first-last frame / multi-reference / video-to-video |
| Grok video, Kling video, Seedance video | each vendor's video API |
| OpenAI TTS / transcription, Volcengine ASR, ElevenLabs music, … | audio |
| Generic sync / async | relays that speak this app's own request envelope |

**Upstreams that only accept public URLs** (e.g. reference images / videos over the OpenAI Video protocol): configure an S3-compatible bucket under **Settings → Storage** (设置 → 存储) (MinIO, Alibaba OSS, Tencent COS, Volcengine TOS, R2, AWS S3). Reference media is uploaded there and the upstream receives a short-lived signed URL; your library stays local.

Settings also cover agent skills, prompts, image presets, marketing options and characters, concurrency and logs, upstream request logs, and diagnostics (database, ffmpeg, H.264 encoder, fonts, Linux video decoder).

## Where your data lives

| Platform | Default location |
| --- | --- |
| macOS | `~/Library/Application Support/xtv` |
| Windows | `%APPDATA%\xtv` |
| Linux | `$XDG_DATA_HOME/xtv` (defaults to `~/.local/share/xtv`) |

It contains `pg/` (database), `media/` (assets and outputs), `logs/` and `backups/` (database backups taken before each upgrade). Open it from Settings → General, or point `XTV_DATA_DIR` somewhere else.

⚠️ API keys are stored **in plain text** in the database. Clear them in Settings before sharing your data folder.

## Build from source

Requirements: Go 1.26 (from `go.mod`; an older Go downloads the toolchain automatically) · Node 20.20.0 (`.nvmrc`) · pnpm 10.32.1. The desktop shell is **Wails v3** — the `wails3` CLI is installed automatically at a pinned version by the build script (into `build/bin/tools/`), nothing to install by hand.

```bash
pnpm install --frozen-lockfile
make pg       # embedded PostgreSQL (verified against build/third_party.lock)
make fonts    # typesetting fonts (SHA-256 verified)

# Windows (the only desktop platform migrated in this branch): web build + resources + xtv.exe, output in build/bin/
pwsh -File taihang/scripts/build_desktop.ps1

# or build the Windows installer (database, ffmpeg and fonts included), output in build/dist/
make package
```

⚠️ The macOS / Linux desktop toolchains are **not yet migrated to Wails v3** in this branch (the upstream v2 flow no longer works); backend, contracts and all tests stay cross-platform, but desktop packaging is Windows-only for now.

Releasing: push a `v*` tag and GitHub Actions builds the Windows installer and uploads it as a draft release.

Checks before committing:

```bash
make check     # internal-info scan + format + lint + contract + typecheck + tests + build
make test-it   # database integration tests (embedded PostgreSQL, no docker)
make help      # all targets
```

See [CONTRIBUTING.md](CONTRIBUTING.md) before contributing (written in Chinese; issues and PRs in English are welcome).

## License

xtv is released under the [Apache License 2.0](LICENSE).

Bundled third-party components (PostgreSQL, FFmpeg, fonts, the director's 3D mannequins and MediaPipe, …) and their licenses are listed in [NOTICE](NOTICE). The dependency license list is generated by `build/gen-licenses.sh`, which fails on any GPL / AGPL dependency.
