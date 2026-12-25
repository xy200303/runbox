# Runbox on Windows

Runbox installs natively on Windows 10 / 11 and Windows Server (`amd64` and `arm64`) and drives Linux sandbox containers through Docker Desktop's named pipe (`\\.\pipe\docker_engine`).

- **Binaries**: `C:\Program Files\Runbox\runbox.exe` and `runboxd.exe` (or `%LOCALAPPDATA%\Programs\Runbox` for non-elevated user installs)
- **Configuration**: `C:\ProgramData\Runbox\runboxd.env`
- **Workspaces & State**: `C:\ProgramData\Runbox\workspaces\` and `C:\ProgramData\Runbox\state\`
- **Logs**: `C:\ProgramData\Runbox\logs\runboxd.log` (`runbox logs -f`)
- **Windows Service**: `RunboxDaemon` (managed automatically by `runbox start`, `runbox stop`, `runbox restart`, and `runbox upgrade`)
