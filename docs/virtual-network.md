# Virtual handset network

## Playing on one device

Open ARAM normally. The desktop and Android apps run the virtual handset network inside the emulator process. Authentication, shared rankings, supported game purchases and the virtual SMS mailbox are ready without starting a second program.

Choose **Tools → My Virtual Number** to see the number assigned to this instance, even before opening a game. Two ARAM instances under the same OS account get different numbers and share rankings and mailboxes. An instance keeps its number when changing games. On exit the number becomes available again. Set `ARAM_NETWORK_NUMBER` before launch if you want to reserve a particular number for a player across launches.

ARAM stores the ranking database and SMS mailbox in `ARAM/network` under the user's configuration directory, for example `%APPDATA%\ARAM\network` on Windows. Closing one emulator leaves the other instances and their data available.

## Connecting different devices

To share a network across computers, run the standalone `aram-networkd` on the host with a database path of your choice. Bind it to the host's LAN address. Set `ARAM_NETWORK_SERVER` on each emulator to the server URL and assign each player a different `ARAM_NETWORK_NUMBER`. For example, if the server's address is `192.168.1.50`, start the server there with:

```powershell
.\aram-networkd.exe -listen 192.168.1.50:17840 -db aram-rankings.json
```

Then start each client with its own number:

```powershell
$env:ARAM_NETWORK_SERVER = 'http://192.168.1.50:17840'
$env:ARAM_NETWORK_NUMBER = '09900000001'
.\aram.exe
```

Existing private servers can keep their current URL and databases. To build the standalone server from source, run `go run ./cmd/aram-networkd` in `aram-networkd`.

## Rankings

Welusia submits a clear time and reads the fastest times and its position. Priston Tale submits a level and experience total and reads its position. The built-in network persists shared scores across restarts, independently of emulator save states.

Existing ranking-only setups can keep using `ARAM_RANKING_SERVER` and `ARAM_RANKING_NUMBER`. An explicit ranking server overrides Networkd for scores. Clear the server overrides to use the built-in network in the native app. Explicit `ARAM_HTTP_ROUTES` take priority for their mapped game origins.

The Welusia integration test loads three SKT instances. Two use Networkd and a third uses an exact HTTP route. The test checks all three rows using the game's original Java client. The Priston Tale test runs the original JAR ranking method. Its archived package lacks the WMR file. The WIPI-C HTTP and KTF MSF HTTP tests exercise their guest APIs with synthetic requests.

## Game authentication and virtual purchases

The built-in network and standalone server accept the same supported WIPI carrier requests and GNEX32, KTF or SKVM game socket requests. The daemon responds to the recovered GPANG authentication and billing commands, including the purchase commands in the Demon Hunter corpus. Billing returns the modeled acknowledgment or virtual balance. The server does not charge a payment account or keep a purchase ledger. DragonEyes and Snowboard also have modeled exchanges. Funter serves data mounted from the local game package.

## SMS between virtual handsets

On one computer, open ARAM twice and look up the receiving instance's number in **Tools → My Virtual Number**. Enter the receiving handset's number in a supported game's send screen. When ARAM displays the outgoing request, select **Send Virtual SMS**. On the receiving handset, open a game with a message inbox and choose **Tools → Receive SMS from Virtual Network**. Each action fetches one waiting message and preserves its original encoding. Messages wait on the daemon across restarts, in `<ranking-db>.sms.json`. The virtual numbers are addresses on this daemon.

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
