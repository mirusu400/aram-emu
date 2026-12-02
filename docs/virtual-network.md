# Virtual handset network

## Rankings

Welusia submits a clear time, requests the fastest times, and reads its own position. Priston Tale submits a level and experience total and reads its position. ARAM answers the supported game URLs in-process by default. Local rankings are part of the emulated machine's save state.

To share scores between players, run the ranking server from the product repository.

```powershell
go run ./cmd/aram-rankd -listen 127.0.0.1:17840 -db rankings.json
```

In another PowerShell window, set the server and a virtual handset number before launching ARAM.

```powershell
$env:ARAM_RANKING_SERVER = 'http://127.0.0.1:17840'
$env:ARAM_RANKING_NUMBER = '09900000001'
go run ./cmd/aram
```

Give each player a different virtual number of 1–12 digits. Welusia uses that number on the scoreboard. If the setting is omitted, the game supplies its handset identity, which can be identical on multiple emulator instances. For LAN play, use the server machine's LAN address in both the listen address and the client URL. Run one server per database file. The server persists personal bests across restarts. Loading an emulator save state leaves shared scores on the server. Removing `ARAM_RANKING_SERVER` selects the local board for the next launch.

Three SKT Welusia instances loaded by the product factory registered scores over HTTP. Two used the ranking server setting. A third used an exact HTTP route and parsed all three rows with the original Java client. The Priston Tale check runs the original JAR ranking method. The archived package used for that check lacks its WMR file. The WIPI-C HTTP and KTF MSF HTTP adapters have been tested through their guest APIs with synthetic requests.

## Incoming SMS

Open a supported title and choose **Tools → Receive Virtual SMS...**. With the Korean interface, choose **도구 → 가상 문자 수신...**.

- On a WIPI handset with an implemented inbox, enter a virtual sender number and message. ARAM encodes the text in the handset's Korean encoding. The sender field accepts 1–12 digits and the message can occupy up to 255 encoded bytes. Games retrieve messages through their supported inbox API.
- On a running GNEX32 title with an SMS callback, enter up to four unsigned event values. Decimal and `0x` hexadecimal values are accepted. These are the notification words exposed by Mobile C.

The WIPI implementations cover KTF WIPI-C handset SMS, Java MSF message sockets, and the LGT Raptor Java bridge. The inbox and read cursor are included in save states. With Dragonroad and Nurse Tycoon 2, the product backend saved the sender and EUC-KR message bytes and restored the slot. Neither game opened the inbox during the first 240 frames tested.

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

Separate additional destination pairs with commas. Built-in emulated endpoints continue to run locally. Unmapped guest connections return failure. The browser player has no native TCP transport. A replacement server must speak the protocol expected by the game.
