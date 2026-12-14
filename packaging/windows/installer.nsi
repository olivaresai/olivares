; SPDX-FileCopyrightText: 2026 Olivares AI
; SPDX-License-Identifier: AGPL-3.0-only
; Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
;
; The Olivares AI setup for Windows: Welcome, License, Install, Finish. build-installer.sh compiles it
; with makensis and these defines: VERSION (the package version), FILEVERSION (four numbers),
; PAYLOAD (folder with olivares-wsl.tar, olivares.deb, olivares.version, setup.ps1, LICENSE.txt,
; DISCLAIMER.txt, NOTICE.txt, olivares.ico, launcher.exe), OUTFILE, and SIGNCMD (the signing command; %1 is the file).
;
; Command line (documented in docs-site how-to/install-on-windows, "Silent install"):
;   /S or /quiet        no window; Windows restarts by itself when it must, unless /norestart
;   /norestart          never restart: exit code 3010 says a restart is due; the setup resumes
;                       at the next sign-in of the same user
;   PUBLICHOST=<name>   the name other machines type (default: this PC's name)
;   LAN=0               this PC only: no firewall rule, no LAN address
;   AUTOSTART=0         do not start with Windows
;   OPEN=0|1            open the console at the end (default 1 with a window, 0 silent)
;   LOG=<file>          the setup log (default %ProgramData%\Olivares AI\Logs)
;   /D=<folder>         program folder (default %ProgramFiles%\Olivares AI); must be last
; Uninstall: "Olivares AI" in Settings > Apps, or uninstall.exe [/S] [KEEPDATA=0|1] (silent default 1).
; Exit codes: 0 installed, 3010 installed for now and a restart is due, 1 failed, 2 cancelled.

Unicode true
ManifestDPIAware true
ManifestSupportedOS all
RequestExecutionLevel admin
SetCompressor /SOLID lzma
SetCompressorDictSize 64

!include "MUI2.nsh"
!include "LogicLib.nsh"
!include "FileFunc.nsh"
!include "x64.nsh"

!ifndef VERSION | FILEVERSION | PAYLOAD | OUTFILE
  !error "build-installer.sh passes VERSION, FILEVERSION, PAYLOAD and OUTFILE"
!endif

!define PRODUCT "Olivares AI"
!define UNINSTKEY "Software\Microsoft\Windows\CurrentVersion\Uninstall\OlivaresAI"
!define POWERSHELL '"$WINDIR\Sysnative\WindowsPowerShell\v1.0\powershell.exe" -NoProfile -NonInteractive -ExecutionPolicy Bypass'

Name "${PRODUCT}"
OutFile "${OUTFILE}"
InstallDir "$PROGRAMFILES64\${PRODUCT}"
BrandingText "${PRODUCT} ${VERSION}"
ShowInstDetails show
ShowUninstDetails show

VIProductVersion "${FILEVERSION}"
VIFileVersion "${FILEVERSION}"
VIAddVersionKey /LANG=0 "ProductName" "${PRODUCT}"
VIAddVersionKey /LANG=0 "ProductVersion" "${VERSION}"
VIAddVersionKey /LANG=0 "FileVersion" "${VERSION}"
VIAddVersionKey /LANG=0 "FileDescription" "${PRODUCT} Setup"
VIAddVersionKey /LANG=0 "CompanyName" "${PRODUCT}"
VIAddVersionKey /LANG=0 "LegalCopyright" "Copyright 2026 ${PRODUCT}. AGPL-3.0-only."

!ifdef SIGNCMD
  !finalize '${SIGNCMD} "%1"' = 0
  !uninstfinalize '${SIGNCMD} "%1"' = 0
!endif

Var Silent
Var Resume
Var NoRestart
Var PublicHost
Var Lan
Var Autostart
Var Open
Var LogFile
Var KeepData
Var Rc
Var PcName
Var PcDomain
Var FinishTitleText

!define MUI_ICON "${PAYLOAD}\olivares.ico"
!define MUI_UNICON "${PAYLOAD}\olivares.ico"
!define MUI_ABORTWARNING
!define MUI_WELCOMEFINISHPAGE_BITMAP "${PAYLOAD}\wizard.bmp"
!define MUI_UNWELCOMEFINISHPAGE_BITMAP "${PAYLOAD}\wizard.bmp"
!define MUI_HEADERIMAGE
!define MUI_HEADERIMAGE_RIGHT
!define MUI_HEADERIMAGE_BITMAP "${PAYLOAD}\header.bmp"
!define MUI_HEADERIMAGE_UNBITMAP "${PAYLOAD}\header.bmp"
!define MUI_WELCOMEPAGE_TITLE "$(WelcomeTitle)"
!define MUI_WELCOMEPAGE_TEXT "$(WelcomeText)"
!define MUI_PAGE_CUSTOMFUNCTION_PRE SkipOnResume
!insertmacro MUI_PAGE_WELCOME
!define MUI_LICENSEPAGE_TEXT_TOP "$(LicenseTop)"
!define MUI_PAGE_CUSTOMFUNCTION_PRE SkipOnResume
!insertmacro MUI_PAGE_LICENSE "${PAYLOAD}\LICENSE.txt"
!insertmacro MUI_PAGE_INSTFILES
!define MUI_FINISHPAGE_TITLE "$FinishTitleText"
!define MUI_FINISHPAGE_TEXT "$(FinishText)"
!define MUI_FINISHPAGE_TEXT_REBOOT "$(RebootText)"
!define MUI_FINISHPAGE_RUN
!define MUI_FINISHPAGE_RUN_TEXT "$(OpenText)"
!define MUI_FINISHPAGE_RUN_FUNCTION OpenConsole
!insertmacro MUI_PAGE_FINISH

!insertmacro MUI_UNPAGE_CONFIRM
!insertmacro MUI_UNPAGE_INSTFILES
!insertmacro MUI_UNPAGE_FINISH

!include "strings.nsh"

Function SkipOnResume
  ${If} $Resume == 1
    Abort
  ${EndIf}
FunctionEnd

; KEY=value from the command line, else the default.
!macro Option VAR KEY DEFAULT
  ClearErrors
  ${GetOptions} $R0 "${KEY}=" ${VAR}
  ${If} ${Errors}
    StrCpy ${VAR} "${DEFAULT}"
  ${EndIf}
!macroend

!macro Flag VAR KEY
  ClearErrors
  ${GetOptions} $R0 "${KEY}" $R1
  ${IfNot} ${Errors}
    StrCpy ${VAR} 1
  ${EndIf}
!macroend

Function .onInit
  ${IfNot} ${RunningX64}
    MessageBox MB_OK|MB_ICONSTOP "$(NeedX64)" /SD IDOK
    SetErrorLevel 1
    Quit
  ${EndIf}
  SetRegView 64
  ${GetParameters} $R0
  StrCpy $Silent 0
  StrCpy $Resume 0
  StrCpy $NoRestart 0
  !insertmacro Flag $Silent "/quiet"
  ${If} $Silent == 1
    SetSilent silent
  ${EndIf}
  ${If} ${Silent}
    StrCpy $Silent 1
  ${EndIf}
  !insertmacro Flag $Resume "/resume"
  !insertmacro Flag $NoRestart "/norestart"
  !insertmacro Option $PublicHost "PUBLICHOST" ""
  !insertmacro Option $Lan "LAN" "1"
  !insertmacro Option $Autostart "AUTOSTART" "1"
  !insertmacro Option $LogFile "LOG" ""
  ${If} $Silent == 1
    !insertmacro Option $Open "OPEN" "0"
  ${Else}
    !insertmacro Option $Open "OPEN" "1"
  ${EndIf}
  ${If} $Lan != 0
    StrCpy $Lan 1
  ${EndIf}
  StrCpy $FinishTitleText "$(FinishTitle)"
  ; The name the Finish page gives for other computers: PUBLICHOST, else the one setup.ps1 declares,
  ; this PC's name with its primary DNS suffix, or <name>.local when it has none. The bare PC name is
  ; a single label, which no passkey can belong to.
  ReadRegStr $PcName HKLM "SYSTEM\CurrentControlSet\Services\Tcpip\Parameters" "Hostname"
  ${If} $PcName == ""
    ReadEnvStr $PcName COMPUTERNAME
  ${EndIf}
  ReadRegStr $PcDomain HKLM "SYSTEM\CurrentControlSet\Services\Tcpip\Parameters" "Domain"
  ${If} $PcDomain == ""
    StrCpy $PcName "$PcName.local"
  ${Else}
    StrCpy $PcName "$PcName.$PcDomain"
  ${EndIf}
  ${If} $PublicHost != ""
    StrCpy $PcName $PublicHost
  ${EndIf}
  ${If} $Autostart != 0
    StrCpy $Autostart 1
  ${EndIf}
  ; Values reach PowerShell inside double quotes: refuse a quote rather than mis-parse it.
  ${If} $PublicHost != ""
    Push $PublicHost
    Push '"'
    Call StrHas
    Pop $R1
    ${If} $R1 == 1
      MessageBox MB_OK|MB_ICONSTOP "PUBLICHOST must be a host name" /SD IDOK
      SetErrorLevel 1
      Quit
    ${EndIf}
  ${EndIf}
FunctionEnd

; StrHas: Push haystack, Push needle; Pop 1 or 0.
Function StrHas
  Exch $R1
  Exch
  Exch $R2
  Push $R3
  Push $R4
  StrLen $R4 $R1
  StrCpy $R3 0
  loop:
    StrCpy $0 $R2 $R4 $R3
    StrCmp $0 "" no
    StrCmp $0 $R1 yes
    IntOp $R3 $R3 + 1
    Goto loop
  yes:
    StrCpy $R1 1
    Goto done
  no:
    StrCpy $R1 0
  done:
  Pop $R4
  Pop $R3
  Pop $R2
  Exch $R1
FunctionEnd

Section "Olivares AI" SecMain
  SectionIn RO
  SetShellVarContext all
  InitPluginsDir
  SetOutPath "$PLUGINSDIR"
  File "${PAYLOAD}\setup.ps1"

  ; Optional values go on the command line only when set: Windows PowerShell (the powershell.exe
  ; Windows ships, not PowerShell 7) drops an empty quoted argument of -File and then misreads the
  ; next one.
  StrCpy $R3 ""
  ${If} $LogFile != ""
    StrCpy $R3 '-LogFile "$LogFile"'
  ${EndIf}
  StrCpy $R2 $R3
  ${If} $PublicHost != ""
    StrCpy $R2 '$R3 -PublicHost "$PublicHost"'
  ${EndIf}

  DetailPrint "$(Checking)"
  nsExec::ExecToStack '${POWERSHELL} -File "$PLUGINSDIR\setup.ps1" -Phase Check -Lan $Lan $R3'
  Pop $Rc
  Pop $R1
  ${If} $Rc != 0
    DetailPrint $R1
    MessageBox MB_OK|MB_ICONSTOP "$(CannotInstall)$\r$\n$\r$\n$R1" /SD IDOK
    SetErrorLevel 1
    Abort
  ${EndIf}
  DetailPrint $R1

  ; The resume after a restart runs this very setup again, from a copy that outlives %TEMP%. It goes
  ; into %ProgramData%\Olivares AI only now: the check above made that folder writable by
  ; administrators and SYSTEM alone, so no other account can replace what the resume task runs.
  ${If} $EXEPATH != "$APPDATA\${PRODUCT}\Setup\OlivaresAI-Setup.exe"
    CreateDirectory "$APPDATA\${PRODUCT}\Setup"
    CopyFiles /SILENT "$EXEPATH" "$APPDATA\${PRODUCT}\Setup\OlivaresAI-Setup.exe"
  ${EndIf}

  ; WSL 2 first: when Windows must restart, nothing else is unpacked before the restart.
  nsExec::ExecToLog '${POWERSHELL} -File "$PLUGINSDIR\setup.ps1" -Phase Platform -SourceDir "$EXEDIR" -Lan $Lan $R3'
  Pop $Rc
  ${If} $Rc == 3010
    StrCpy $FinishTitleText "$(RestartTitle)"
    SetRebootFlag true
    SetErrorLevel 3010
    ${If} $Silent == 1
    ${AndIf} $NoRestart == 0
      Reboot
    ${EndIf}
    Return
  ${EndIf}
  ${If} $Rc == 0
    DetailPrint "$(Unpacking)"
    File "${PAYLOAD}\olivares-wsl.tar"
    File "${PAYLOAD}\olivares.deb"
    File "${PAYLOAD}\olivares.version"
    File "${PAYLOAD}\wsl.conf"
    nsExec::ExecToLog '${POWERSHELL} -File "$PLUGINSDIR\setup.ps1" -Phase Install -Payload "$PLUGINSDIR" -SourceDir "$EXEDIR" -Lan $Lan -Autostart $Autostart $R2'
    Pop $Rc
    Delete "$PLUGINSDIR\olivares-wsl.tar"
    Delete "$PLUGINSDIR\olivares.deb"
  ${EndIf}
  ${If} $Rc != 0
    MessageBox MB_OK|MB_ICONSTOP "$(InstallFailed)" /SD IDOK
    SetErrorLevel 1
    Abort
  ${EndIf}

  ; Installed: the program folder, the Start menu entry and the Apps entry.
  SetOutPath "$INSTDIR"
  File "${PAYLOAD}\setup.ps1"
  File "${PAYLOAD}\olivares.ico"
  File "${PAYLOAD}\LICENSE.txt"
  File "${PAYLOAD}\DISCLAIMER.txt"
  File "${PAYLOAD}\NOTICE.txt"
  File "/oname=Olivares AI.exe" "${PAYLOAD}\launcher.exe"
  WriteUninstaller "$INSTDIR\uninstall.exe"
  CreateShortCut "$SMPROGRAMS\${PRODUCT}.lnk" "$INSTDIR\Olivares AI.exe" "" "$INSTDIR\olivares.ico" 0 SW_SHOWNORMAL "" "$(ShortcutText)"
  WriteRegStr HKLM "${UNINSTKEY}" "DisplayName" "${PRODUCT}"
  WriteRegStr HKLM "${UNINSTKEY}" "DisplayVersion" "${VERSION}"
  WriteRegStr HKLM "${UNINSTKEY}" "Publisher" "${PRODUCT}"
  WriteRegStr HKLM "${UNINSTKEY}" "DisplayIcon" "$INSTDIR\olivares.ico"
  WriteRegStr HKLM "${UNINSTKEY}" "InstallLocation" "$INSTDIR"
  WriteRegStr HKLM "${UNINSTKEY}" "UninstallString" '"$INSTDIR\uninstall.exe"'
  WriteRegStr HKLM "${UNINSTKEY}" "QuietUninstallString" '"$INSTDIR\uninstall.exe" /S'
  WriteRegStr HKLM "${UNINSTKEY}" "URLInfoAbout" "https://olivares.ai"
  WriteRegStr HKLM "${UNINSTKEY}" "HelpLink" "https://docs.olivares.ai/how-to/install-on-windows/"
  WriteRegDWORD HKLM "${UNINSTKEY}" "NoModify" 1
  WriteRegDWORD HKLM "${UNINSTKEY}" "NoRepair" 1
  ; The size on this PC's disk: the program folder plus the Linux environment.
  ${GetSize} "$INSTDIR" "/S=0K" $R1 $R2 $R3
  ${GetSize} "$APPDATA\${PRODUCT}\WSL" "/S=0K" $R4 $R2 $R3
  IntOp $R1 $R1 + $R4
  WriteRegDWORD HKLM "${UNINSTKEY}" "EstimatedSize" $R1
  RMDir /r "$APPDATA\${PRODUCT}\Setup"
  SetErrorLevel 0
  ${If} $Silent == 1
  ${AndIf} $Open == 1
    Call OpenConsole
  ${EndIf}
SectionEnd

Function OpenConsole
  ${If} $Open == 0
    Return
  ${EndIf}
  ${If} $Silent == 1
    nsExec::Exec '${POWERSHELL} -File "$INSTDIR\setup.ps1" -Phase Open -Silent'
  ${Else}
    nsExec::Exec '${POWERSHELL} -File "$INSTDIR\setup.ps1" -Phase Open'
  ${EndIf}
  Pop $R1
FunctionEnd

; --- uninstall ----------------------------------------------------------------------------------

Function un.onInit
  SetRegView 64
  SetShellVarContext all
  ${GetParameters} $R0
  !insertmacro Option $KeepData "KEEPDATA" ""
  ${If} $KeepData == ""
    ${If} ${Silent}
      StrCpy $KeepData 1
    ${Else}
      MessageBox MB_YESNOCANCEL|MB_ICONQUESTION "$(KeepDataQuestion)" /SD IDYES IDYES keep IDNO drop
      Abort
      keep:
        StrCpy $KeepData 1
        Goto chosen
      drop:
        StrCpy $KeepData 0
      chosen:
    ${EndIf}
  ${EndIf}
FunctionEnd

Section "Uninstall"
  ${If} $KeepData == 0
    StrCpy $R1 ""
  ${Else}
    StrCpy $R1 "-KeepData"
  ${EndIf}
  nsExec::ExecToLog '${POWERSHELL} -File "$INSTDIR\setup.ps1" -Phase Uninstall $R1'
  Pop $Rc
  ${If} $Rc != 0
    MessageBox MB_OK|MB_ICONSTOP "$(UninstallFailed)" /SD IDOK
    SetErrorLevel 1
    Abort
  ${EndIf}
  Delete "$SMPROGRAMS\${PRODUCT}.lnk"
  Delete "$INSTDIR\setup.ps1"
  Delete "$INSTDIR\olivares.ico"
  Delete "$INSTDIR\LICENSE.txt"
  Delete "$INSTDIR\DISCLAIMER.txt"
  Delete "$INSTDIR\NOTICE.txt"
  Delete "$INSTDIR\Olivares AI.exe"
  Delete "$INSTDIR\uninstall.exe"
  RMDir "$INSTDIR"
  DeleteRegKey HKLM "${UNINSTKEY}"
  ${If} $KeepData == 0
    RMDir /r "$APPDATA\${PRODUCT}"
  ${EndIf}
SectionEnd
