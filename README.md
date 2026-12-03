<p align="center">
  <img src="https://aram.mir.sh/assets/icon.png" width="120" alt="ARAM">
</p>

<h1 align="center">ARAM</h1>

<p align="center">
  <b>Archived Runtime for ARM Mobiles</b><br>
  Bring Korean feature-phone WIPI, SKVM, and Raptor software back to life, on your computer, phone, or straight in the browser.
</p>

<p align="center">
  <a href="https://aram.mir.sh/en/"><b>🌐 Website</b></a> ·
  <a href="https://aram.mir.sh/en/#play"><b>▶ Play in your browser</b></a> ·
  <a href="https://github.com/mirusu400/aram-emu/releases"><b>⬇ Download</b></a>
</p>

<p align="center">
  <a href="https://github.com/mirusu400/aram-emu/actions/workflows/build.yml"><img src="https://github.com/mirusu400/aram-emu/actions/workflows/build.yml/badge.svg" alt="build"></a>
</p>

---

## What is ARAM?

ARAM is an emulator for **Korean feature-phone software**, the small games and
apps that ran through WIPI, SKVM, and Raptor-family runtimes in the 2000s. Point
it at a program you're allowed to use, and ARAM runs it again on modern hardware.

> 한국 피처폰의 WIPI·SKVM·Raptor 게임과 앱을 지금의 PC·폰·브라우저에서 다시 실행하는 오픈소스 에뮬레이터입니다.

It runs on **Windows, Linux, macOS, and Android**, and there's a full
**in-browser version**, no install required.

## Try it now

- **▶ Play in your browser:** open **[aram.mir.sh](https://aram.mir.sh/en/#play)**,
  press *Launch ARAM*, then `File ▸ Open` a file you own. Everything runs locally
  in your browser; nothing is uploaded.
- **⬇ Download the app:** grab the latest build for your system.

An integrity-pinned player link can open the installed app directly:

```text
https://aram.mir.sh/player/?app=https%3A%2F%2Fexample.com%2Fgame.zip&sha256=<64-hex-digest>
```

Android opens verified `aram.mir.sh/player/` links in ARAM. The web player also
shows **Open in installed ARAM app**, which uses the `aram://open` protocol on
Windows, macOS, and Android. ARAM downloads only HTTPS packages with the exact
SHA-256 in the link, limits them to 32 MiB, saves them in its private persistent
library, and then opens the ordinary product path. Recent-file entries and
per-title save data therefore survive relaunches without asking the user to pick
the file again.

| | Download (latest stable) |
|---|---|
| **Windows** | [aram-windows-amd64.zip](https://github.com/mirusu400/aram-emu/releases/latest/download/aram-windows-amd64.zip) |
| **macOS** (Apple silicon) | [aram-macos-arm64.tar.gz](https://github.com/mirusu400/aram-emu/releases/latest/download/aram-macos-arm64.tar.gz) |
| **Linux** | [aram-linux-amd64.tar.gz](https://github.com/mirusu400/aram-emu/releases/latest/download/aram-linux-amd64.tar.gz) |
| **Android** | [aram-android-universal.apk](https://github.com/mirusu400/aram-emu/releases/latest/download/aram-android-universal.apk) |

Prefer the bleeding edge? Every change to the project is also published as a
[**Nightly**](https://github.com/mirusu400/aram-emu/releases/tag/nightly) build.
You can pick **Stable** or **Nightly** on the dedicated [download page](https://aram.mir.sh/en/download/).

## What can it run?

ARAM has two ways to bring old software back:

### 📱 Run apps and games
Load a KTF WIPI, SKT SKVM, or LGT Raptor-family app or game and ARAM runs it
directly, providing the phone services it expects: display, sound, input,
storage, and timing. Exact results vary by title, carrier, device profile, and
input hash; use the [milestone-based compatibility record](https://aram.mir.sh/en/compatibility/)
instead of treating runtime support as a blanket playability claim.

### 🔌 Boot a whole phone *(experimental)*
Select **File > Open Firmware Directory** and choose the extracted directory containing
`C215.03.21.BIN` to run a Motorola C215. After HELLOMOTO, the handset searches for cellular
service. Briefly press End to open the home screen. You can enter numbers, open Phonebook
with the left softkey, or browse Recent Calls with the right softkey.

The same picker accepts the 8 MiB Motorola V60s 8610 02.0F.05 JTAG image in its own directory.
It boots to the monochrome home screen. The original handset reports **Invalid Battery** because
the emulated battery has no identification chip, and **No Service** with no cellular network.
Press Menu to browse the phone or a number key to open the dialer.

For the Motorola C139 E86.1.0.01 and C155 0.4.84, the picker starts with the offline
SIM inserted. Use the right softkey at the clock setup screen to continue to the home
screen. The C155 requires its matching LP12 language pack and M304 flex alongside the
base image. The Menu key opens the original phone menu.

On a fresh Samsung handset, let each service screen finish before using **Reset**.
Reset preserves the flash that the firmware has just initialized.

| Firmware directory | First startup and verified controls |
|---|---|
| SCH-W320 DC18 | Reset after the first provisioning screen prints `Success !!`. On each of the two setup questions, press Right and OK to select No. The NATE home appears. The left softkey opens the handset lock prompt. |
| SCH-W340 DC18 | Wait for preload completion, reset, then wait for NV rebuild success and reset again. The clock and wallpaper appear. The left softkey opens the nine-item T Service menu. |
| SCH-W410 CL10 | Reset after successful formatting, then reset after NV rebuild completes. The home screen accepts numbers and the left softkey opens T Service. Right selects Sounds. |

Point ARAM at an authorized Samsung phone firmware set and it runs the original
boot chain through the product's experimental system mode. In **v0.2.0** the
verified boundary is:

| Exact firmware set | Verified milestone |
|---|---|
| SCH-W830 DL21 / DA18 | Fresh-media provisioning, power-cycle cold boot, home screen, verified keys, and a built-in app |
| SCH-W770 DA05 | Fresh-media provisioning, power-cycle cold boot, physical HOLD input, and the SKT home screen |
| SCH-W860 DA06 | Fresh-media provisioning, power-cycle cold boot, and the home screen; its keypad remains unverified |
| SCH-W210 / W240 / W270 / W290 / W300 / W330 / W390 / W420 / W460 | Exact QCSBL-to-OEMSBL handoff only, not a display or full-boot claim |

See the [v0.2.0 release article](https://aram.mir.sh/en/releases/v0-2-0/) and
[system-firmware evidence](https://github.com/mirusu400/aram-core/blob/e624402/docs/system-firmware-progress.md)
for the dated scope. Camera, cellular service, Bluetooth, and arbitrary built-in
or downloaded app compatibility remain outside these device claims.

## Features

- **Virtual handset network.** The desktop and Android apps start with a built-in virtual network. Welusia and Priston Tale share rankings, and supported WIPI titles can exchange virtual SMS. Find your number under **Tools → My Virtual Number**. See the [setup and verified coverage](docs/virtual-network.md).
- **Runs everywhere**, Windows, Linux, macOS, Android, and the browser.
- **No installer needed to try it**, the web version runs the real emulator in a tab.
- **Save states & rewind**, snapshot a game and jump back anytime.
- **Cheats, debugger, and patching**, the full toolbox for tinkering.
- **Custom controls**, remap your keyboard or gamepad, or use the on-screen keypad.
- **One-click bug reports**, export a redacted debug bundle and file an issue from inside the app.

## How honest is it?

ARAM is under active development, and it tracks application progress in clear
steps: *recognized → loads → executes → first frame → playable → complete*.
Release notes describe what changed; they do not by themselves prove that every
title reaches the same milestone. Public compatibility claims include an exact
ARAM version, verification date, runtime or device profile, and privacy-safe
input identity so you can tell exactly what was tested.

## Bring your own files

**You supply the software you want to run.** ARAM works with firmware, games,
and other material that you already own or are authorized to use, and it stays
an independent, community project.

---

## For developers

ARAM is split into focused, independent repositories that this one integrates
into the shipping product:

| Repository | Responsibility |
|---|---|
| [`aram-emu`](https://github.com/mirusu400/aram-emu) | Product integration, packaging, releases, roadmap *(this repo)* |
| [`aram-core`](https://github.com/mirusu400/aram-core) | Headless Go core, loaders, ARM/Thumb CPU, profiles, WIPI runtime, save states |
| [`aram-frontend`](https://github.com/mirusu400/aram-frontend) | Shared UI, desktop & mobile hosts, menus, input, overlays |
| [`aram-cheat`](https://github.com/mirusu400/aram-cheat) | Cheat database, keyed by the loaded-image hash |

Run the integrated desktop app from a checkout:

```powershell
go run ./cmd/aram
go run ./cmd/aram path\to\your-input.dat
```

Build the browser version:

```powershell
$env:GOOS = "js"; $env:GOARCH = "wasm"
go build -o web/aram.wasm ./cmd/aram-web
# then serve web/ (index.html + wasm_exec.js + aram.wasm)
```

Every push builds and tests ARAM on Windows, Linux, and macOS, binds the Android
product, and refreshes the rolling `nightly` release. Deeper documentation lives
in [`docs/`](docs/):

- [Architecture & dependency direction](docs/architecture.md)
- [Core / frontend integration contract](docs/integration.md)
- [Cross-platform strategy](docs/platforms.md)
- [Implementation roadmap & release gates](docs/roadmap.md)
- [Frontend requirements](docs/frontend.md)
- [Compatibility evidence policy](docs/compatibility.md)
- [Repository ownership](docs/repositories.md)
- [Android host & local APK build](android/README.md)

## License

Licensed under the [PolyForm Noncommercial License 1.0.0](LICENSE.md).
Noncommercial use (personal projects, research, education, hobby builds) is
free. Commercial use, including shipping a product or service built on this
code, requires a separate license from the copyright holder.
