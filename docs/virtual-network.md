# Virtual handset network

## Localhost server

Start `aram-networkd` from the desktop package in a directory where it can write its ranking database. On Windows use the following command.

```powershell
.\aram-networkd.exe -listen 127.0.0.1:17840 -db aram-rankings.json
```

In a second window in the package directory, start ARAM on that network.

```powershell
$env:ARAM_NETWORK_SERVER = 'http://127.0.0.1:17840'
$env:ARAM_NETWORK_NUMBER = '09900000001'
.\aram.exe
```

Give each player a different 1–12 digit number. An emulator without an override uses the daemon's default number, set with `-number`. The emulator obtains its profile on the first request that needs the configured server. The daemon supplies the handset identity and stores shared rankings and virtual messages. The emulator delivers LGT callbacks on the guest frame clock. A failed profile lookup can be retried on a later game request.

For a source checkout, run `go run ./cmd/aram-networkd` from `aram-networkd`, or use the compatible `go run ./cmd/aram-rankd` launcher from `aram-emu`. For LAN play, bind the server to its LAN address and use that address in the client URL. Run one daemon per database file.

## Rankings

Welusia submits a clear time and reads the fastest times and its position. Priston Tale submits a level and experience total and reads its position. By default ARAM handles these game URLs in-process and includes the local board in save states. Networkd persists shared scores across restarts, independently of emulator save states.

Existing ranking-only setups can keep using `ARAM_RANKING_SERVER` and `ARAM_RANKING_NUMBER`. An explicit ranking server overrides Networkd for scores. Unset both server variables to use the local board. Explicit `ARAM_HTTP_ROUTES` take priority for their mapped game origins.

The Welusia integration test loads three SKT instances. Two use Networkd and a third uses an exact HTTP route. The test checks all three rows using the game's original Java client. The Priston Tale test runs the original JAR ranking method. Its archived package lacks the WMR file. The WIPI-C HTTP and KTF MSF HTTP tests exercise their guest APIs with synthetic requests.

## Game authentication and virtual purchases

With `ARAM_NETWORK_SERVER` set, supported WIPI carrier requests and GNEX32, KTF or SKVM game socket requests go to the daemon through their corresponding client adapters. The daemon responds to the recovered GPANG authentication and billing commands, including the purchase commands in the Demon Hunter corpus. Billing returns the modeled acknowledgment or virtual balance. The server does not charge a payment account or keep a purchase ledger. DragonEyes and Snowboard also have modeled exchanges. Funter serves data mounted from the local game package.

## SMS between virtual handsets

Start two instances with the same `ARAM_NETWORK_SERVER` and different `ARAM_NETWORK_NUMBER` values. Enter the receiving handset's number in a supported game's send screen. When ARAM displays the outgoing request, select **Send Virtual SMS**. On the receiving handset, open a game with a message inbox and choose **Tools → Receive SMS from Virtual Network**. Each action fetches one waiting message and preserves its original encoding. Messages wait on the daemon across restarts, in `<ranking-db>.sms.json`. The virtual numbers are addresses on this daemon.

## Manual SMS input

Open a supported title and choose **Tools → Receive Virtual SMS...**. With the Korean interface, choose **도구 → 가상 문자 수신...**.

- On a WIPI handset with an implemented inbox, enter a virtual sender number and message. ARAM encodes the text in the handset's Korean encoding. The sender field accepts 1–12 digits and the message can occupy up to 255 encoded bytes. Games retrieve messages through their supported inbox API.
- On a running GNEX32 title with an SMS callback, enter up to four unsigned event values. Decimal and `0x` hexadecimal values are accepted. These are the notification words exposed by Mobile C.

The WIPI implementations cover KTF WIPI-C handset SMS, Java MSF message sockets, and the LGT Raptor Java bridge. The inbox and read cursor are included in save states. With Dragonroad and Nurse Tycoon 2, the product backend received an SMS from a second virtual number over localhost, saved the sender and original binary payload, and restored the slot. The tested game sequences did not open an in-game message screen.

## WIPI and SKVM replacement HTTP servers

Map a game's exact HTTP or HTTPS origin to a replacement server before starting desktop ARAM. The game can keep using its original URL. The path and query go to the replacement origin.

```powershell
$env:ARAM_HTTP_ROUTES = 'http://scores.example=http://127.0.0.1:8080'
```

Separate additional pairs with commas. An explicit route takes precedence over the built-in reply for that origin. It also lets a replacement server implement game protocols beyond the bundled leaderboards. Unmapped URLs retain the runtime's existing offline behavior.

## GNEX32 replacement TCP servers

The native product can route a specific guest TCP destination to a replacement server you operate. For example, this PowerShell setting forwards connections for a synthetic guest address to a local listener.

```powershell
$env:ARAM_NETWORK_ROUTES = '192.0.2.10:17002=127.0.0.1:27002'
```

Separate additional destination pairs with commas. Built-in protocol handlers take precedence over explicit TCP mappings. When a network server is configured, supported virtual services use that server. Unmapped guest connections return failure. The browser player has no native TCP transport. A replacement server must speak the protocol expected by the game.
