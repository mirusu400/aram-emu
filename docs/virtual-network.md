# Virtual handset network

## Playing on one device

Open ARAM normally. The desktop and Android apps run the virtual handset network inside the emulator process. Authentication, shared rankings, supported game purchases and the virtual SMS mailbox are ready without starting a second program.

Choose **Tools → My Virtual Number** to see your number. Two ARAM instances under the same OS account get different numbers and share rankings and mailboxes. Each keeps its number when changing games.

To keep a number across launches, open **Tools → Handset Profiles** before loading a game, enter a name and choose **Create profile**. On your next launch, select the saved handset and choose **Use profile**. Messages sent while that handset is closed wait for its return. You can also launch directly into a saved handset by setting `ARAM_NETWORK_PROFILE` to its name. Without a profile, ARAM assigns a temporary number. An explicit `ARAM_NETWORK_NUMBER` or `ARAM_NETWORK_SERVER` takes precedence.

ARAM stores rankings, SMS mailboxes, handset profiles and KOIN balances in `ARAM/network` under the user's configuration directory, for example `%APPDATA%\ARAM\network` on Windows. Closing one emulator leaves the other instances and their data available.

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

In the GNEX game **검정고무신 청소시간**, choose **랭킹보기** and press **# 다음**. ARAM opens the game's ranking page inside the emulator. Select **쉬움**, **보통** or **어려움** to see that difficulty's five highest scores and your own position. Submitting a score after completing the game keeps your personal best for that difficulty under your virtual handset number.

The following KTF BREW games show rankings on their original game screens.

- **카트라이더 레이싱** sends the RP earned in races when you select **랭킹 업데이트**. The main screen then shows your RP and position.
- **라그나로크 도둑편** submits your saved character's score and shows its position through **RANKING** on the title screen.
- **라그나로크 카프라퀘스트** asks whether to check your standing when you start a new game. After ending an adventure, accept score registration to see the ranking table. It orders players by total experience, then zeny. The title screen's separate **랭킹보기** menu asks for the carrier's My Ranking Pack applet.

Many more original ranking screens use their own server protocols: KTF BREW titles from Entaz, Gravity, MFORMA, MJoynet, netgamepack, Com2uS, Gamevil, PNJ, Manastone, Softzen, game-top, hanmobile and others, LGT titles such as 알바타이쿤2, 검은방2 and 무한의룩, and SKT GNEX/GVM score pages such as 강호동의 천생연분. The Rankings row of the aram-networkd README lists every supported game. Titles that need the carrier's separate My Ranking Pack applet, or content downloaded from the original server, remain unavailable.

Existing HTTP ranking setups can keep using `ARAM_RANKING_SERVER` and `ARAM_RANKING_NUMBER`. BREW ranking datagrams use the built-in network or `ARAM_NETWORK_SERVER`. Explicit `ARAM_HTTP_ROUTES` take priority for in-game HTTP requests to their mapped origins.

The Welusia integration test loads three SKT instances. Two use Networkd and a third uses an exact HTTP route. The test checks all three rows using the game's original Java client. The Priston Tale test runs the original JAR ranking method. Its archived package lacks the WMR file. The WIPI-C HTTP and KTF MSF HTTP tests exercise their guest APIs with synthetic requests.

To verify the GNEX handset page with your own package, set `ARAM_REFERENCE_CLEAN_RANKING` and run `go test ./integration -run TestReferenceCleanRanking -count=1`. For the BREW games, set any of `ARAM_KART_RACING_PACKAGE`, `ARAM_KAFRA_QUEST_PACKAGE` or `ARAM_RAGNAROK_THIEF_PACKAGE` to its original archive and run `go test ./integration -run TestReferenceBREWRankings -count=1`. Every other connected game has an opt-in reference test in `integration/*_reference_test.go`. Set the test's `ARAM_*_PACKAGE` variable to the original archive; unset variables skip their games.

## Game authentication and virtual purchases

The built-in network and standalone server accept the same supported WIPI carrier requests and GNEX32, KTF or SKVM game socket requests. In KTF Demon Hunter, each virtual handset starts with 9,999 KOIN. Confirming a KOIN purchase deducts the price shown by the game. The next balance check reflects that purchase, including after a restart. Balances and checkout receipts live in `<ranking-db>.koin.json`. The game's separate phone-bill option returns a simulated acknowledgment. All payments are virtual.

The service also handles the recovered GPANG authentication requests and selected DragonEyes and Snowboard exchanges. Funter serves data mounted from the local game package.

In LGT WIPI **간호사 타이쿤 2**, use **네트워크 → 꽁 충전하기** to add virtual currency. Choose **꽁 선물하기**, enter the amount and the other handset's virtual number, then confirm. On the other handset, choose **꽁 선물받기**. The game shows the sender and amount. Each gift can be collected once. Queued gifts persist in `<ranking-db>.nurse.json`.

Set `ARAM_NURSE_TYCOON_PACKAGE` to the original LGT archive and run `go test ./integration -run TestReferenceNurseTycoonGifts -count=1` to check a transfer between two handsets.

The original Demon Hunter shop shows **9,999 KOIN** for a new handset, deducts **2 KOIN** for the super pickaxe, and displays **9,997 KOIN** on the next check. The opt-in integration test opens the bundled save and buys the pickaxe using the game's controls. It restarts the handset and opens the same shop to check the remaining balance. Set `ARAM_DEMON_HUNTER_PACKAGE` to the original KTF ZIP to run `go test ./integration -run TestReferenceDemonHunterKOINShop -count=1`.

## KTF BREW 영웅서기 1 솔티아의 바람

With a saved character, open the game's network menu, choose **상점 입장**, select the character, then choose **내 창고**. Items, cards and gold deposited there can be withdrawn after restarting the game and server. Use the same handset profile to return to the same warehouse.

To repeat the equipment transfer, set `ARAM_HEROES_LORE_PACKAGE` to the KTF archive and `ARAM_HEROES_LORE_SAVE` to a `savedata.bin` with Ian unlocked and a transferable item in his first inventory slot. Run `go test ./integration -run TestReferenceHeroesLoreWarehouse -count=1`. The test uses a temporary copy of the save.

## SMS between virtual handsets

On one computer, open ARAM twice and look up the receiving instance's number in **Tools → My Virtual Number**. Enter that number in a supported game's send screen. When ARAM displays the outgoing request, select **Send Virtual SMS**. Leave the receiving game running. A supported inbox receives waiting messages automatically in their original encoding. Delivery resumes when a paused game continues. **Tools → Receive SMS from Virtual Network** also lets you fetch one message manually. Messages wait across restarts in `<ranking-db>.sms.json`.

## Manual SMS input

Open a supported title and choose **Tools → Receive Virtual SMS...**. With the Korean interface, choose **도구 → 가상 문자 수신...**.

- On a WIPI handset with an implemented inbox, enter a virtual sender number and message. ARAM encodes the text in the handset's Korean encoding. The sender field accepts 1–12 digits and the message can occupy up to 255 encoded bytes. Games retrieve messages through their supported inbox API.
- On a running GNEX32 title with an SMS callback, enter up to four unsigned event values. Decimal and `0x` hexadecimal values are accepted. These are the notification words exposed by Mobile C.

The WIPI implementations cover KTF WIPI-C handset SMS, Java MSF message sockets, and the LGT Raptor Java bridge. The inbox and read cursor are included in save states. Dragonroad and Nurse Tycoon 2 received two messages from another local handset during normal frame execution. Loading a saved state restored the sender and the original binary messages. A test WIPI-C game also reads the arriving sender and text through the handset API and draws them on its own screen.

## KTF BREW Jinjja Janggi

Open **네트웍 접속** in the original KTF BREW game. The handset reads a Korean bulletin from the built-in network and shows **공지 사항**. Press **확인** to enter the lobby. **랭킹 보기** on the main menu reads the virtual server's leaderboard.

To play on one computer, open two emulator instances and load the game in each. From the first handset's lobby, choose **대국방보기**, press **0** to create a room, and confirm the game clocks. On the second handset, open **대국방보기** and select that room. Confirm the formation on both handsets to start playing. Both players see the opponent's moves. Resigning records a win and a loss against the handset numbers. To share the game between devices, use the standalone server settings above.

Players start at 18급. The local leaderboard sorts by wins, then by fewest losses, then by registration order. Spectating and friend invitations are still unsupported.

Set `ARAM_JANGGI_PACKAGE` to your original KTF BREW archive to run the private integration tests with `go test ./integration -run TestReferenceJanggi -count=1`.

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
