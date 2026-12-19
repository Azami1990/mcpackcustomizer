# MC Pack Customizer

A small tool that applies your own extra mods and config changes to a Minecraft modpack, on Windows and Linux. It has a simple page in your web browser and a full command line for headless servers. You describe the changes once in a **profile** (a JSON file). After that, setting up a fresh instance or updating to a new pack version takes a single run.

This repository includes one profile, [`profiles/gtnh-2.9`](profiles/gtnh-2.9/profile.json): the extra mods and config changes from a GT New Horizons 2.9.x guide shared by HamCorp. Other folders under `profiles/` are ignored by git, so your own profiles stay private.

The tool itself is not tied to any pack.

## Download

Get the ZIP for Windows or Linux from the [releases page](https://github.com/Azami1990/mcpackcustomizer/releases) and unpack it completely, so the `profiles` folder stays next to the program.

- **Windows:** double-click `mcpackcustomizer.exe`. The program is not signed, so Windows may show a SmartScreen warning.
- **Linux:** run `./mcpackcustomizer` (if needed, `chmod +x mcpackcustomizer` first). The Linux version has not been tested on a real system yet.

This is a test version. Make a copy of your instance or server first, and start with a dry run. If something goes wrong, please [open an issue](https://github.com/Azami1990/mcpackcustomizer/issues) with the log. Check it for private details such as your user name in folder paths before you post it.

## How it works

The tool looks at what is already in the instance and only does what is missing. Running it twice changes nothing the second time.

1. **Questions first.** You give it your instance or server folder and say whether this is a **new setup** or an **update**. Then it asks about the optional parts of the profile. Answers are saved in `answers.json` next to the profile, so the next update runs without questions. Only newly added options are asked.
2. **Mods.** Each mod has a file name pattern such as `rwg2-*.jar`, where `*` is the version.
   - Not installed: it is downloaded and copied.
   - An older version is installed: you are asked whether to replace it. The old file is backed up.
   - The same version is installed: skipped.
   - A newer version is installed: it is kept and reported as skipped. The tool never downgrades.
   - The versions cannot be compared (e.g. a release next to a preview build): you are asked. The default is to keep the installed file.
   - The mod is disabled in the instance (`x.jar.disabled`, the way Prism and MultiMC disable mods): it is left disabled and not installed a second time.
3. **Enable / disable.** Toggles rename mod files to `x.jar.disabled` and back, so a pack's own mods can be switched off or on. Mods are enabled before step 2 (so they can be updated in the same run) and disabled after it (so a mod the profile installs can be disabled right away).
4. **Files.** Files shipped with the profile (for example shader settings) are copied.
5. **First start.** If config files the profile needs do not exist yet, the tool asks you to start the game or server once and waits.
6. **Configs.** Only the listed settings are changed. Comments, order and formatting stay as they are. Every changed file is backed up first.
7. **World (new setup only).** Settings marked as world settings, such as `level-type`, are applied. The tool then offers to delete the server's freshly generated world so it is recreated with the new settings. It only offers this when nothing failed, `level-name` is a plain folder name (not a nested path like `worlds/main`), and the folder really is a world (it has a `level.dat` and no server files).

Close the game or server before running the tool. A jar that is still in use cannot be replaced, and the tool then leaves everything as it was.

Next to the profile the tool keeps:
- `downloads/<target>/`: the download cache. Files without a direct link go here too.
- `answers.json`: your saved answers.
- `backups/<date>_<side>/`: the original of every replaced or changed file.

Files are replaced atomically, so an interrupted run never leaves half-written jars or configs.

## Usage

### In the browser

Start the program without options, for example by double-clicking it. It opens a page in your web browser where you choose the folder, the profile and the optional parts, then click **Dry run** or **Apply**. Questions that come up during a run appear on the page. **Stop here** ends the run at that point: everything done before it is kept, and the steps after it are missing until you run it again.

- **Folder:** your Prism Launcher instances are listed. For anything else, use **Browse…** or type the path.
- **Profile:** the list shows `*.json` next to the program and `profiles/*/profile.json` below that folder, the folder above it, and the current folder.
- **Optional parts:** preselected with your saved answers. **Apply** saves what you choose.

The page is only reachable from your own computer, and only through the address the program prints. Do not share that address. Keep the program's window open while you use the page. The program ends when you click **Quit**, or about two minutes after you close the page. A run that is still working is finished first, and an open question (such as the first start of the game) waits for up to two hours. Open the printed address again to continue.

### On the command line

Any option except `-gui` uses the console. So does a start over SSH, on Linux without a graphical session, or when the input comes from a file or a pipe. Use `-cli` to get the console questions on a desktop. You can drag the instance folder into the window when it asks for the path.

For a Prism Launcher instance, give either the instance folder or its `.minecraft` folder. For a server, give the folder with `server.properties`.

```
mcpackcustomizer [options]

  -profile file   profile JSON (default: profile.json or the only .json next to the program)
  -path folder    instance or server folder (asked if not given)
  -mode new|update
  -side client|server   (detected if not given)
  -dry-run        show what would change, write nothing
  -yes            take every default answer without asking
  -reconfigure    ask the optional questions again
  -cli            ask on the console, never open the page
  -gui            open the page; -profile, -path, -mode and -side preselect it
  -no-browser     with -gui: only print the address of the page
  -version
```

Example: try a profile against a server without touching anything:

```
mcpackcustomizer -profile profiles/gtnh-2.9/profile.json -path "D:/servers/gtnh" -mode update -dry-run
```

## Profile format

```jsonc
{
  "name": "My setup",
  "credits": "Where the settings come from",
  "firstStartHint": "Text shown when config files are missing",
  "newSetup": { "deleteServerWorld": true },

  "mods": [{
    "name": "RWG2", "version": "2.0.9",
    "target": "mods",                 // folder inside the instance
    "match": "rwg2-*.jar",            // exactly one '*', where the version is; all other characters are literal
    "url": "https://…/rwg2-2.0.9.jar",// direct download; without it the user is asked to download from "page"
    "page": "https://…",
    "side": "both", "optional": true, "default": true,
    "requires": ["OtherMod"],         // only if these mods are selected too
    "description": "Shown when asking"
  }],

  "toggles": [{
    "name": "DefaultServerList",
    "match": "defaultserverlist-*.jar",  // name of the enabled file, exact or with one '*'
    "enabled": false,                    // false: rename to .jar.disabled, true: rename back
    "target": "mods"                     // default "mods"
  }],

  "files": [{ "source": "shaderpacks/settings.txt", "target": "shaderpacks" }],

  "configs": [{
    "file": "config/enderio/EnderIO.cfg",   // relative to the game folder, may contain '*'
    "format": "forge",                       // forge (.cfg default), properties, ranks
    "settings": { "travelAnchorCooldown": 10, "ranks/enabled": true, "retention_policy": ["6h:all", "2d:1h"] },
    "only": "new",                           // apply only for a new setup
    "ask": { "level-type": { "question": "…", "options": [{ "value": "RWG2", "label": "…" }], "default": "RWG2" } }
  }]
}
```

Fields shared by mods, toggles, files and configs:

| Field | Meaning |
|---|---|
| `side` | `client`, `server` or `both` (default) |
| `optional` | `true` asks the user. `default` sets the preselected answer (true if not given). |
| `requires` | Names of mods that must be selected for this entry to apply |
| `only` | `new`: applies only when setting up a new world |
| `description` | Shown when asking |

Supported config formats:

- **forge**: Forge `.cfg` files. Give the setting name without the type prefix (`I:`, `B:`) and without quotes. If the same name exists in several categories, put the end of the category path in front, like `ranks/enabled`. The tool refuses ambiguous names. It never adds settings that do not exist, because the mod generates these files. A JSON array replaces all entries of a list setting (`S:name <` … `>`); `[]` empties it.
- **properties**: `key=value` files such as `server.properties` or shader options. Missing keys are added.
- **ranks**: ServerUtilities `ranks.txt`. Set `"ranks": ["*"]` for all ranks or list rank names. Missing keys are added to each rank.

Values are compared without regard to case, so `rwg2_continents` already counts as `RWG2_CONTINENTS`. List entries are compared exactly.

A toggle only renames files that are already in the instance. If no file matches, it is reported as skipped. If both `x.jar` and `x.jar.disabled` exist, nothing is renamed and the tool reports an error, so you can delete the one you do not want.

## Building

Requires Go 1.24 or newer.

```
go test ./...
GOOS=windows GOARCH=amd64 go build -trimpath -o dist/mcpackcustomizer.exe .
GOOS=linux   GOARCH=amd64 go build -trimpath -o dist/mcpackcustomizer .
```

## License

[GPL-3.0](LICENSE). The mods and shaders a profile refers to are downloaded from their own project pages and have their own licenses. The settings in `profiles/gtnh-2.9` come from a guide by HamCorp.
