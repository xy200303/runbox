# Runbox on Windows

Runbox installs natively on Windows 10 / 11 and Windows Server (`amd64` and `arm64`) and drives Linux sandbox containers through Docker Desktop's named pipe (`\\.\pipe\docker_engine`).

- **Binaries**: `C:\Program Files\Runbox\runbox.exe` and `runboxd.exe` (or `%LOCALAPPDATA%\Programs\Runbox` for non-elevated user installs)
- **Configuration**: `C:\ProgramData\Runbox\runboxd.env`
- **Workspaces & State**: `C:\ProgramData\Runbox\workspaces\` and `C:\ProgramData\Runbox\state\`
- **Logs**: `C:\ProgramData\Runbox\logs\runboxd.log` (`runbox logs -f`)
- **Windows Service**: `RunboxDaemon` (managed automatically by `runbox start`, `runbox stop`, `runbox restart`, and `runbox upgrade`)

## Running commands from PowerShell

Run `runbox upgrade --check` to check for a release or `runbox upgrade` to install it.
For a system installation in `%ProgramFiles%\Runbox`, an ordinary terminal requests
Windows UAC approval before installing, forcing a reinstall or reconfiguring.
Approve the prompt to continue in a new administrator window. The original terminal
waits for that process to finish. Canceling leaves the installation unchanged.
Checking for updates and finding no update both skip the prompt.

Installations created with `install.ps1 -UserScope` use a background process and
keep configuration, state and logs under `%LOCALAPPDATA%\Runbox`. They upgrade
without an administrator prompt.

System service operations (`start`, `stop`, `restart`) and commands that write
protected configuration (`setup`, `mode`, `cluster init`, `join`, `schedule`,
`mirror`, `pull --save`) use the same approval flow. A rejected prompt or
failed service operation stops the command. Only user installations manage
a detached process. `logs` requests approval only after a read denial.

The installer and CLI restrict the default machine configuration to SYSTEM
and Administrators. Reinstalling or running `runbox start` with the updated
CLI applies the permissions to an existing file. Use an elevated terminal
to read the stored master token. For Admin API commands from an ordinary
terminal, supply `RUNBOX_TOKEN` and, when needed, `RUNBOX_ADMIN_URL` through
the caller's environment.
