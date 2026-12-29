# API for consoles

Plain HTTP requests with a file as the body, so even a small homebrew can use it. No JSON has to be sent, and the status code is enough to know what happened.

Create a key on the Consoles page. Send it with every request in one of these headers:

```
X-Device-Key: ss_…
Authorization: Bearer ss_…
```

A key belongs to one platform and only sees that platform's saves. The platform is an id made from the console you typed, such as `xbox360` for "Xbox 360" or `steam-deck` for "Steam Deck". The web page shows the name as you typed it.

## Send a save

```
PUT /api/v1/saves/{game}/{profile}/{file}?name=…&saved=…
```

The body is the file itself. A save made of several files should be sent as one archive, such as a `.psu` or `.zip`.

| Part | What it is |
| --- | --- |
| `game` | The game's id on the console, such as `4D5307E6` or `SLUS-20312`. Up to 64 letters, digits, `.`, `-` or `_`. |
| `profile` | Whose save it is: a user, a memory card slot. The same characters. |
| `file` | A plain file name, up to 120 characters. Use the same name each time: each new content becomes a new version of it. |
| `name` | Optional. The game's name, shown on the web page. Without it, the title can be [looked up online](../README.md#titles-and-covers) if `game` is the console's own id for it, or the name with dashes on consoles that have no ids. |
| `saved` | Optional. When it was saved, as a Unix time in seconds. Leave it out if the console's clock can't be trusted. |

```sh
curl -T save.bin -H "X-Device-Key: $KEY" \
  "http://server:8080/api/v1/saves/4D5307E6/player1/save.bin?name=Halo%203"
```

| Status | Meaning |
| --- | --- |
| `202` | Received. It is uploaded in the background, even if the console is turned off now. |
| `200` | Already have it, nothing to do. It is fine to send every save each time. |
| `400` | A name is not allowed, or the file is empty. The `error` field says why. |
| `401` | Unknown key. |
| `413` | Too large. The limit is 1 GB. |

## Fetch a save

```
GET /api/v1/saves?game={game}&profile={profile}
```

Lists stored versions, newest first. Both filters are optional.

```json
{"saves": [{"id": "9f2c…", "game": "4D5307E6", "profile": "player1", "file": "save.bin", "saved": 1767000000, "size": 40960, "sha256": "ab12…"}]}
```

```
GET /api/v1/versions/{id}
```

Returns the file. Check it against `sha256` before replacing a save on the console.

## Send a cover

```
PUT /api/v1/games/{game}/cover
```

The body is a PNG, JPEG or WebP picture of at most 2 MB. Optional.

## Check the connection

```
GET /api/v1/ping
```

```json
{"device": "Living room", "platform": "xbox360", "time": 1767000000}
```
