# Personal DevPack (PDP)

[简体中文](README.md) | **English**

PDP is a local **MCP server** that lets your existing agent help you maintain your Linux development environment: record software you want to keep, decide which configs are worth backing up, create config snapshots, and provide the inventory and verification data needed for recovery or migration.

It connects over stdio to MCP clients such as opencode and Claude CLI, and detects the native package manager at runtime: **pacman** (Arch family), **apt** (Debian/Ubuntu family), **dnf** (Fedora/RHEL family). All state lives in local, human-readable JSON and plain directories—no database or remote service required.

You can send the project link or this README to an LLM and ask it to help with installation.

## Two examples

### Example 1: Ask the agent to draft an inventory

You say to the agent:

> Inspect this machine, then draft a backup inventory to add to PDP.

The agent typically proceeds as follows:

1. `pdp_system_info` reads the distribution and the detected package manager;
2. `pdp_package_query` checks install status and source for candidate packages in one batch;
3. `pdp_path_inspect` gathers evidence about candidate config directories (metadata only—never file contents);
4. it shows you the "package + config path + reason" list and calls `pdp_list_add` only after you confirm each item.

PDP never scans your machine for software on its own: candidates come from the agent's knowledge of the environment, and only items you confirm enter the list.

### Example 2: Back up one application's config

You say to the agent:

> Add ghostty to the list and back up its configuration.

The agent can do this through PDP:

1. `pdp_list_add` records ghostty's version, source, and your intent to keep it;
2. the agent proposes the config location, then checks `~/.config/ghostty` metadata with `pdp_path_inspect`, without using its own tools to read file contents;
3. after agreeing on scope with you, `pdp_scope_set` saves the backup paths and reasons;
4. `pdp_backup_sync` previews changes first, then creates the real snapshot.

Ask "has anything changed since the last backup?" and the agent can answer with the same tool's `dry_run`—no ad-hoc file comparison needed.

## Full capability list

| Tool | When to use |
|---|---|
| `pdp_system_info` | Inspect the OS, architecture, detected package manager, current user, and PDP state directory |
| `pdp_package_query` | Query install status, version, and source through the native package manager in one batch (pacman foreign packages are labeled AUR); read-only, never touches the list |
| `pdp_list_add` | Add or update an entry to keep; packages that are not installed can be recorded too; re-adding restores a soft-deleted entry |
| `pdp_list_remove` | Soft-delete an entry, keeping history and backup scope; never uninstalls software |
| `pdp_list_check` | Compare recorded version, source, and install state against the actual system; read-only, never edits the list |
| `pdp_list_show` | Show active entries, type counts, backup scope, and list revision |
| `pdp_path_inspect` | Check existence, type, mode, first-level directory entries, and sensitive markers; metadata only |
| `pdp_scope_set` | Save the backup scope for one package: include, exclude, or explicitly do not back up; every decision needs a reason |
| `pdp_backup_sync` | Create a snapshot from the confirmed scope; `dry_run` previews additions, modifications, and deletions without writing |

PDP only tracks software you explicitly name; it never scans the whole machine. Recording software does not automatically back up its config—the backup scope is decided separately.

## Supported distributions

| Backend | Distributions |
|---|---|
| `pacman` | Arch Linux, Manjaro, EndeavourOS, CachyOS, Garuda, and other Arch-family systems |
| `apt` | Debian, Ubuntu, Linux Mint, Pop!_OS, Kali, Raspberry Pi OS, and other Debian-family systems |
| `dnf` | Fedora, RHEL, CentOS Stream, Rocky, AlmaLinux, Nobara, and other Fedora/RHEL-family systems |

The backend is detected at runtime from the `ID` / `ID_LIKE` fields in `/etc/os-release`; each machine uses a single native backend. Without a supported package manager, system queries, list checks, and list writes return an explicit error; config scope and backup still work.

PDP does not maintain cross-distro package-name mappings: package names can differ across distributions, so the agent checks them with `pdp_package_query`, discusses replacements with you, and reports honestly. Systems with a different model—`rpm-ostree` (Silverblue/Kinoite), NixOS, Gentoo—are not currently supported.

## Backup scope and snapshots

- **Include and exclude**: paths are absolute or start with `~`; an `exclude` must sit inside an `include`, and every path stores a reason and decision time.
- **Three states**: unset scope means "not discussed yet" and prompts during backup; `include: false` means explicitly not backed up; only `include: true` enters the snapshot.
- **Change detection**: `dry_run` reports `added`, `modified`, `deleted`, and warnings compared with the previous snapshot—useful for routine checks.
- **Single snapshot**: each successful real sync replaces the previous snapshot; a new snapshot replaces the old one only after it is fully built, so a failure or interruption never damages the old one.
- **Faithful copying**: directories are copied recursively minus excludes; symlinks are stored as links and their targets are never followed.
- **Auditable ledger**: `manifest.json` records each file's original path, size, mode, mtime, SHA-256, link info, and the source list revision.
- **Sensitive hits are reported**: SSH private keys, `.pem`, `.netrc`, `.pgpass`, AWS credentials, etc. that match the built-in sensitive floor are marked; non-explicitly-named hits inside the scope are listed in `floor_included[]` for you to keep or exclude.

Snapshots sync in one direction only—**machine → PDP backup**—and never write back to machine config. Snapshots are plain local files; they are not encrypted and no history is kept.

## Recovery and migration

PDP does not provide a recovery tool that installs packages or overwrites configs. Recovery is executed by the agent following the flow in `pdp://guide`, using the host shell and host approval UI:

1. Bring the whole `PDP_HOME` to the new machine;
2. Use the list and `pdp_package_query` (the new machine's own backend) to determine what needs installing;
3. Install official-repo packages via the host shell after confirmation, choosing `sudo pacman -S`, `sudo apt install`, or `sudo dnf install` based on the recorded source; route AUR or manual sources to explicit manual steps, and if a package name does not exist on the new machine, verify first and discuss a replacement;
4. Restore configs from the snapshot with `cp -a`, confirming how to handle any existing target config first;
5. Verify with `sha256sum` against the manifest and report restored, skipped, and failed items.

Use `~` paths in scopes for the smoothest same-username migration; if the username changes or absolute paths were stored, check target paths and the old paths in the snapshot.

## MCP resources

| URI | Contents |
|---|---|
| `pdp://state/inventory` | Raw inventory JSON, including soft-deleted entries and scope archives |
| `pdp://system/profile` | System overview JSON, same source as `pdp_system_info` |
| `pdp://backup/manifest` | Full file ledger of the current snapshot; absent before the first backup |
| `pdp://guide` | Capability map, standard workflow, and recovery flow for the agent |

Resources return current state on each read; subscription push is not supported. Clients without resource support can still read the inventory and system info via the corresponding tools.

## Data storage

The state directory is chosen in this order:

1. `PDP_HOME`;
2. `$XDG_DATA_HOME/pdp`;
3. `~/.local/share/pdp`.

Default layout:

```text
~/.local/share/pdp/
├── list.json                  # software inventory, backup scope, reasons, revision
└── backups/
    └── <snapshot ID>/
        ├── manifest.json      # file list, SHA-256, snapshot metadata
        └── home/...           # mirrored directory tree by original absolute path
```

For example, `/home/alice/.config/ghostty/config.ghostty` is stored at:

```text
PDP_HOME/backups/<snapshot ID>/home/alice/.config/ghostty/config.ghostty
```

The whole `PDP_HOME` can be copied directly for migration, and its JSON and snapshot files can be inspected in any editor.

## Security boundaries

- PDP writes only `list.json` and `PDP_HOME/backups/`; it never installs, uninstalls, or upgrades software, and never modifies machine config.
- `pdp_path_inspect` never reads file contents; during backup, file bytes are used only for copying and hashing and never enter PDP's tool results or logs.
- Removing an entry is a soft delete; backup-scope decisions keep reasons and timestamps for review and revision.
- PDP does not back up the whole system or home directory, does not sync bidirectionally across machines, and includes no remote storage, scheduled sync, compression/encryption, or automatic recovery.

The host agent's own shell/read capabilities are outside PDP's control; system modifications such as recovery should still go through host approval and user confirmation.

## Build and setup

We recommend sending the project link or this README to an LLM and asking it to help with installation.

Requires Go 1.27 or a compatible version. From the repository root:

```bash
cd MCP
go build -o pdp ./cmd/pdp
install -Dm755 pdp ~/.local/bin/pdp
```

PDP has no interactive CLI; MCP clients launch it over stdio.

Example opencode configuration:

```json
{
  "mcp": {
    "pdp": {
      "type": "local",
      "command": ["/home/yourname/.local/bin/pdp"],
      "enabled": true
    }
  }
}
```

Claude CLI:

```bash
claude mcp add pdp -- /home/yourname/.local/bin/pdp
```

Replace with the actual binary path. After updating the binary, restart the PDP process in the client.

---

*This is the English translation of [README.md](README.md). If the two versions diverge, the Chinese version is authoritative.*
