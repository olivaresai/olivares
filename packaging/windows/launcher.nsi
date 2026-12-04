; SPDX-FileCopyrightText: 2026 Olivares AI
; SPDX-License-Identifier: AGPL-3.0-only
; Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
;
; "Olivares AI" in the Start menu: opens the console in the signed-in user's browser. While setup is
; pending and this user owns the server's Linux environment, it opens the first-administrator page
; with a fresh one-time token (setup.ps1 -Phase Open). No window of its own.
Unicode true
ManifestDPIAware true
RequestExecutionLevel user
SilentInstall silent
SetCompressor /SOLID lzma
!include "x64.nsh"

!ifndef VERSION | FILEVERSION | PAYLOAD | OUTFILE
  !error "build-installer.sh passes VERSION, FILEVERSION, PAYLOAD and OUTFILE"
!endif
Name "Olivares AI"
OutFile "${OUTFILE}"
Icon "${PAYLOAD}\olivares.ico"
VIProductVersion "${FILEVERSION}"
VIFileVersion "${FILEVERSION}"
VIAddVersionKey /LANG=0 "ProductName" "Olivares AI"
VIAddVersionKey /LANG=0 "ProductVersion" "${VERSION}"
VIAddVersionKey /LANG=0 "FileVersion" "${VERSION}"
VIAddVersionKey /LANG=0 "FileDescription" "Olivares AI"
VIAddVersionKey /LANG=0 "CompanyName" "Olivares AI"
VIAddVersionKey /LANG=0 "LegalCopyright" "Copyright 2026 Olivares AI. AGPL-3.0-only."
!ifdef SIGNCMD
  !finalize '${SIGNCMD} "%1"' = 0
!endif

Section
  nsExec::Exec '"$WINDIR\Sysnative\WindowsPowerShell\v1.0\powershell.exe" -NoProfile -NonInteractive -ExecutionPolicy Bypass -File "$EXEDIR\setup.ps1" -Phase Open'
  Pop $0
SectionEnd
