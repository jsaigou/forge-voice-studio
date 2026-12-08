# Voice Studio

A web app for making voices and speaking with them on your own hardware: describe a voice, clone one from a recording, record one in the
browser, generate speech, and arrange it on a timeline with word highlighting.

Voice Studio does not run speech models itself. It talks to a **speech server**: `forge-tts`, the speech service of
[The Forge](https://github.com/jsaigou/the-forge), which runs the engines and keeps a copy of each voice. What you can do depends on which engines
that server has:

| Feature | Needs |
|---|---|
| Preset voices (nothing to record) | a Kokoro engine |
| Cloning from a recording | a cloning engine (ZONOS3-Mini or Qwen3-TTS base) |
| Describing a voice in words | a Qwen3-TTS voice design engine |

The app shows what your server can do and what is missing. Setting up the engines is done in The Forge.

## Install with The Forge

The Forge's installer can set up the speech service, the Kokoro preset voices and this app on the same machine:

```bash
sudo ./install.sh --target=public --speech=kokoro      # from a checkout of The Forge
```

It runs Voice Studio as a service on `http://127.0.0.1:8090`, connected to the speech service. Cloning and voice design engines cannot be
installed this way yet. To run it yourself instead, read on.

## Run it

You need Go 1.26 or later and `ffmpeg`.

```bash
make run          # http://127.0.0.1:8090 — enter your speech server in Setup
```

Or in a container:

```bash
cp .env.example .env      # your speech server's address and token
docker compose up -d      # http://127.0.0.1:8090
```

Inside a container, `127.0.0.1` is the container itself. `forge-tts` listens on its own machine only by default, so the simplest setup is
`make run` on that machine; a container needs an address under which it can reach the speech server.

To look around without a speech server, `make dev` runs with a stand-in that plays test tones.

## Settings

Settings come from, later ones winning: defaults, an optional `-config` file (see `config.example.json`), what Setup saved in
`<data>/config.json`, the environment, and command-line flags. A speech server set by the environment cannot be changed in Setup.

| Variable | Meaning |
|---|---|
| `VOICE_STUDIO_NODE_URL`, `VOICE_STUDIO_NODE_TOKEN` | The speech server and its token |
| `VOICE_STUDIO_NODE_NAME` | Its name (default `default`). Each voice records under this name where it was sent |
| `VOICE_STUDIO_ALLOWED_HOSTS` | Host names the app is opened under, besides localhost and IP addresses |
| `VOICE_STUDIO_ALIGNER_URL` | Optional word-timing service for the timeline. Without one, word timing is estimated |
| `VOICE_STUDIO_ALIGNER_MODEL` | Engine named in each timing request, for a router that picks one by name |
| `VOICE_STUDIO_FORGE_URL` | Link to your Forge, where speech engines are set up |
| `VOICE_STUDIO_LISTEN`, `VOICE_STUDIO_DATA_DIR`, `VOICE_STUDIO_PROVIDER` | Listen address, data directory, `qwen` (the test stand-in needs `-dev`) |

## Voice samples

**Setup → Samples** sets what voices say in their samples: each voice its own (the default), one text for all, or a long text divided between
them at sentence ends. A voice's own sample is never overwritten.

To give preset voices your own lines, put a `preview-pack.json` in the data directory and restart:

```json
{"voices": {"af_heart": {"lang": "en", "en": "A line."}, "jf_alpha": {"lang": "ja", "en": "A line.", "translated": "一文。"}}}
```

## Who can use it

**Voice Studio has no login.** Anyone who can reach it can use, change and delete every voice. It listens on `127.0.0.1` only unless you change
that. Before making it reachable from other machines, put it on a network where everyone is trusted, and list the names it is opened under in
`VOICE_STUDIO_ALLOWED_HOSTS`. It refuses other host names and changes asked for by other web sites; that is not access control.

## Voices of real people

A cloned voice is built from someone's recording. Get their permission, and use the rights note on each cloned voice to track it.

## Development

```bash
make test
node --test web/test/*.test.mjs
```

## Licence

Apache-2.0. See `LICENSE`. Model names are the property of their owners; the engines and their weights have their own licences.
