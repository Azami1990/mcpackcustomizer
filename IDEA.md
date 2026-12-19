# MC Pack Customizer / Updater: Idee

_Notiz vom 2026-11-29, erweitert am 2026-11-30_

## Worum es geht

Ein YouTuber hat seine GTNH-Einstellungen (Zusatz-Mods und Config-Änderungen) als Anleitung geteilt. Für viele ist die Anleitung zu kompliziert. Außerdem soll das Updaten auf eine neue Packversion einfacher werden: Man installiert das neue Pack und startet das Tool, und alle eigenen Anpassungen landen wieder an ihrem Platz.

Das Tool ist **nicht an ein bestimmtes Pack gebunden**. Es kennt nur übliche Minecraft-Ordner (`mods/`, `config/`, `shaderpacks/` …) und eine Config-Datei („Profil“), die beschreibt, was zu tun ist. Ein GTNH-Profil ist nur ein Beispiel.

Erster Testfall ist **GT New Horizons 2.9.0 bis 2.9.2**, jeweils mit Client und Server. Das Beispiel-Profil dazu ist [profiles/gtnh-2.9/profile.json](profiles/gtnh-2.9/profile.json).

## Entscheidungen

| Thema | Entscheidung |
|---|---|
| Sprache | **Go**. Pro Betriebssystem gibt es eine einzige Datei, die ohne Installation läuft. Builds für Windows und Linux von einem Rechner aus. |
| Optionale Einträge | Beim ersten Lauf **einzeln abfragen, Antworten merken**. Bei späteren Läufen wird nicht erneut gefragt. Neue optionale Einträge im Profil werden dann trotzdem abgefragt. |
| Downloads | **Direktlinks** lädt das Tool selbst: GitHub-Release-Assets und Modrinth-CDN (`cdn.modrinth.com/data/…`). Ohne Direktlink (CurseForge) zeigt es die Seite und wartet, bis die Datei im Ordner neben dem Tool liegt. |
| Packversion | **Wird nicht abgefragt.** Das Tool schaut sich den Ist-Zustand an und entscheidet daraus, siehe nächster Abschnitt. |

## Prinzip: Ist-Zustand statt Packversion

Jeder Schritt prüft zuerst, was schon da ist, und tut nur, was noch fehlt. Dadurch braucht das Profil keine Pack-Versionen, und ein zweiter Lauf ändert nichts mehr.

- **Mods** werden über den Dateinamen erkannt. Das Profil gibt ein Muster wie `rwg2-*.jar` und die gewünschte Version an.
  - Keine passende Datei vorhanden: Mod installieren.
  - Ältere Version vorhanden, z. B. `rwg2-2.0.6.jar` in GTNH 2.9.0: Das Tool fragt, ob die alte Datei ersetzt werden soll, und sichert sie.
  - Gleiche Version vorhanden, z. B. `rwg2-2.0.9.jar` ab GTNH 2.9.1: überspringen.
  - Neuere Version vorhanden: warnen und überspringen, also nicht downgraden.
  - Versionen, die sich nicht vergleichen lassen, z. B. `upstream-preview8-rple-biomes`: Sind sie gleich, wird übersprungen, sonst warnen und fragen.
  - Muster ignorieren Groß-/Kleinschreibung. Mods benennen ihre Dateien uneinheitlich, z. B. `flashbacknh-0.4.0.jar` oder `BetterFoliage-LegacyEdition-1.2.4.jar`.
- **Erster Start:** Fehlen die Config-Dateien aus dem Profil, kommt der Hinweis „Starte Client bzw. Server einmal und beende sie wieder. Danach Enter drücken.“ Sind die Dateien schon da, entfällt der Schritt.
- **Einstellungen:** Hat eine Einstellung schon den gewünschten Wert, wird nichts geschrieben.

Die Frage **„Neu einrichten oder Update?“** bleibt trotzdem. Sie lässt sich nicht aus Dateien ablesen. Sie betrifft nur Einträge, die die Welt verändern, z. B. `level-type` und das Löschen des Welt-Ordners. Bei einem Update werden diese Einträge nie angefasst.

## Ablauf

1. **Start**
   - Pfad zur Instanz bzw. zum Server-Ordner abfragen. Ob es ein Server ist, erkennt das Tool an der `server.properties`.
   - **Neu einrichten oder Update?** abfragen
   - Optionale Einträge abfragen, die noch nicht beantwortet sind
2. **Mods und Shader** nach den Regeln oben installieren, ersetzen oder überspringen
3. **Erster Start**, nur falls Configs fehlen: Hinweis anzeigen und auf Enter warten
4. **Configs ändern**
   - Vorher ein Backup anlegen (Ordner mit Zeitstempel)
   - Nur die aufgeführten Einstellungen ändern, Kommentare und alles andere bleiben unverändert
   - Melden, wenn eine Einstellung nicht gefunden wird, z. B. weil sie in einer neuen Packversion umbenannt wurde
5. **Nur bei „Neu einrichten“:** Welt-Einstellungen setzen, z. B. `level-type` mit Auswahl `RWG2_CONTINENTS` oder `RWG2`. Danach den Welt-Ordner des Servers löschen, aber nur nach Rückfrage.
6. **Zusammenfassung:** was geändert, übersprungen oder nicht gefunden wurde

Wünschenswert: `--dry-run`, das nur anzeigt, was passieren würde.

## Ordner neben dem Tool

```
mcpackcustomizer(.exe)
profile.json          ← das Profil, z. B. gtnh-2.9.json
answers.json          ← gemerkte Antworten zu optionalen Einträgen
downloads/mods/        ← heruntergeladene oder selbst abgelegte Jars (Unterordner, damit er nie mit dem mods/ des Spiels zusammenfällt)
downloads/shaderpacks/ ← heruntergeladene oder selbst abgelegte Shader
backups/              ← Sicherungen ersetzter Mods und geänderter Configs
```

Die Antworten liegen **neben dem Tool, nicht in der Instanz**. Bei einem Pack-Update entsteht meist eine neue Instanz, und die Antworten sollen erhalten bleiben.

## Config-Formate, die das Tool können muss

| Format | Beispiele | Hinweis |
|---|---|---|
| Forge `.cfg` | `EnderIO.cfg`, `Pollution.cfg` | Zeilen wie `I:name=wert` in `kategorie { }`. Namen können Anführungszeichen enthalten (`B:"Activate Pollution"`). Das Profil nennt nur den Namen ohne Typ-Präfix. Kommt ein Name in mehreren Kategorien vor, ist die Form `kategorie/name` nötig, z. B. `ranks/enabled`. |
| `.properties` | `server.properties`, Shader-Optionen | `key=value` |
| ServerUtilities `ranks.txt` | `serverutilities/server/ranks.txt` | Abschnitte `[rank]` mit `key: value`. „For all“ bedeutet: in allen Ranks setzen. |

Weitere Formate (`.json`, `.toml` für neuere Minecraft-Versionen) kommen später, wenn ein Profil sie braucht.

## Felder im Profil

Maßgeblich ist das Format in der [README.md](README.md). Hier nur die Kurzfassung:

- `side`: `client`, `server` oder `both`
- `optional` und `default`: ob ein Eintrag abgewählt werden kann und ob er voreingestellt aktiv ist
- `only`: `new`, d. h. nur beim Neu-Einrichten (Welt-Settings)
- `match`: Dateimuster eines Mods. Das eine `*` im Muster ist die Stelle, an der die Version steht. Die gewünschte Version ergibt sich aus dem Dateinamen in der `url`. `version` ist nur Anzeigetext.
- `target`: Zielordner in der Instanz, z. B. `mods` oder `shaderpacks`
- `url` (Direktlink). Ohne `url` zeigt das Tool die `page` und wartet, bis die Datei in `downloads/<target>/` liegt.
- `ranks`: Liste der Ranks für `ranks.txt`, `["*"]` für alle
- `ask`: Auswahl beim Ausführen mit `options` als Liste (`[{ "value": …, "label": … }]`)
- `requires`: Euphoria Patches und die Shader-Optionen nur, wenn ComplementaryUnbound gewählt ist
- `files`: feste Dateien, die das Profil mitbringt und unverändert kopiert, z. B. die Shader-Einstellungen als `.txt` in `shaderpacks/`. Liegt dort schon eine abweichende Datei gleichen Namens, wird gefragt.

## Erkenntnisse aus GTNH 2.9.0 bis 2.9.2

Das Beispiel-Profil wurde gegen die entpackten Instanzen in `gtnh_versionen/` geprüft, Client und Server jeweils für alle drei Versionen.

- **Client-Pfad:** Eine Prism-Instanz enthält einen Unterordner `.minecraft`, und erst darin liegen `mods/` und `config/`. Das Tool sollte den Instanz-Ordner akzeptieren und selbst in `.minecraft` (bzw. `minecraft`) wechseln.
- **RWG2-Erkennung über den Dateinamen funktioniert:** 2.9.0 hat `rwg2-2.0.6.jar` (wird ersetzt), 2.9.1 und 2.9.2 haben `rwg2-2.0.9.jar` (wird übersprungen). In 2.9.0 liegt zusätzlich das alte `RWG-alpha-1.5.3.jar`. Das Muster `rwg2-*.jar` lässt es in Ruhe.
- **Erster Start ist auch beim Update nötig.** Einige Configs liefert das Pack nicht mit, sie entstehen erst beim ersten Start: `freecam-gtnh.cfg`, `lootgames/games/*.cfg`, und in 2.9.0 auch `rwg2.cfg`. Die Prüfung „fehlt eine Datei aus dem Profil?“ muss also für jede Datei einzeln laufen.
- **Kategorien sind Pflicht:** `enabled` kommt in `serverutilities.cfg` 7-mal vor, in verschachtelten Kategorien (`ranks`, `tasks/cleanup`, `world/logging` …). `ranks/enabled` steht ab Werk auf `false`. Das Tool muss Kategorie-Pfade verstehen und bei mehrdeutigen Namen abbrechen.
- **`ranks.txt` wird mitgeliefert,** mit den Ranks `player`, `vip` und `admin` und unterschiedlichen Werten (100 / 500 / 1000 Claims). „Für alle“ (`"ranks": ["*"]`) überschreibt alle drei.
- **`level-type`:** 2.9.0 liefert `rwg`, ab 2.9.1 `rwg2_continents`, kleingeschrieben. Minecraft liest den Wert ohne Rücksicht auf Groß-/Kleinschreibung. Das Tool sollte beim Vergleich „schon gesetzt?“ deshalb ebenfalls Groß-/Kleinschreibung ignorieren.
- **Kein `shaderpacks/`-Ordner** im Client: Das Tool legt fehlende Zielordner an.
- **Ab-Werk-Werte** sind auslesbar, z. B. `travelAnchorMaxDistance` 512, `SearchRadius` 16, `backup_timer` 30m. Die Zusammenfassung kann „alt → neu“ zeigen.

## Geklärt

- **Direktlinks** für BetterFoliage, DistantHorizons, FlashbackNH und RWG2 stehen im Profil.
- **Distant Horizons gehört auch auf den Server**, damit er die Chunk-Daten an die Clients streamt. Sonst sieht man nur Chunks, die der Client selbst geladen hat.
- **Shader-Einstellungen:** Der Dateiname ist egal, es muss nur eine `.txt` in `shaderpacks/` liegen. Die Datei des YouTubers liegt unter [profiles/gtnh-2.9/shaderpacks/](profiles/gtnh-2.9/shaderpacks/) und wird über `files` kopiert.
- **`shaders.properties`** (Plural; im Guide steht „shader.properties“) (für `separateAo=false`) liegt **nicht in der Zip**. Euphoria Patches legt beim ersten Start einen entpackten Ordner an, die Datei liegt dann unter `.minecraft/shaderpacks/ComplementaryUnbound_r5.9.3 + EuphoriaPatches_1.10.5/shaders/shaders.properties`. Das Tool muss also keine Zips bearbeiten.
  - Die Datei entsteht erst beim ersten Start. Die Regel „fehlende Config, also Hinweis zum ersten Start“ deckt das ab, weil Shader und Euphoria vorher in Schritt 2 installiert werden.
  - Im Profil steht das Muster `ComplementaryUnbound_* + EuphoriaPatches_*`, damit es auch für spätere Versionen passt. Passt es auf mehrere Ordner, z. B. weil noch eine alte gepatchte Version herumliegt, fragt das Tool, welcher gemeint ist.
  - `separateAo` kommt in der Datei **nur einmal** vor, im Abschnitt `# Pipeline Settings`. Das normale Format `.properties` reicht also, eine Sonderregel ist nicht nötig.
  - Euphoria erzeugt den Ordner **nur einmal pro Kombination** aus Shader- und Euphoria-Version. Die Änderung bleibt also erhalten. Erst eine neue Version von Shader oder Euphoria erzeugt einen neuen Ordner, und dann muss das Tool die Einstellung dort erneut setzen. Das passiert bei einem Lauf mit neuen Versionen ohnehin.

- **Weitergeben über GitHub:** Alle Mods und der Shader werden per Link geladen, es werden keine Jars bzw. Zips mitgeliefert. Für ComplementaryUnbound und Euphoria Patches gibt es Direktlinks über die Modrinth-CDN. CurseForge bietet keine, Modrinth schon, über die Version-API (`api.modrinth.com/v2/project/<slug>/version`).
  - **Lizenzen:** Complementary hat eine eigene Lizenz (`LicenseRef-Custom`), Euphoria Patches steht unter MPL-2.0. Mit den Links stellt sich die Frage nach dem Mitliefern nicht mehr.
  - **Shader und Euphoria gehören zusammen:** Jede Euphoria-Version gehört zu genau einer Shader-Version, z. B. `1.10.5-r5.9.3` zu `r5.9.3` und `1.11.x-r5.10` zu `r5.10`. Beide müssen gemeinsam aktualisiert werden.
  - Die Shader-Einstellungsdatei (`.txt`) liegt im Repo bei, sie stammt vom YouTuber. Ihn als Quelle nennen.

## Noch offen

- **Später, optional:** Über die Modrinth-API könnte das Tool selbst nach neueren Versionen suchen. Für die erste Version reichen feste Links.
