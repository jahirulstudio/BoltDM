; BoltDM installer — Next, Next, Finish.
; Per-user install (no admin prompt). Build: makensis BoltDM.nsi
; APPVERSION / EXTVER / EXTID are set at build time for each release.

!define APPNAME "BoltDM"
!define COMPANY "Jahirul Studio"
!ifndef APPVERSION
  !define APPVERSION "2.1.19"
!endif
!ifndef EXTVER
  !define EXTVER "0.4.6"
!endif
!ifndef EXTID
  !define EXTID "ohldboliageoknhjodjbaedcgppdhpam"
!endif

Name "${APPNAME}"
OutFile "BoltDM-Setup.exe"
Unicode True
RequestExecutionLevel user
InstallDir "$LOCALAPPDATA\Programs\BoltDM"
InstallDirRegKey HKCU "Software\BoltDM" "InstallDir"
SetCompressor /SOLID lzma
BrandingText "Developed by Jahirul Islam (Jahirul Studio)"

VIProductVersion "2.1.19.0"
VIAddVersionKey "ProductName" "BoltDM"
VIAddVersionKey "CompanyName" "Jahirul Studio"
VIAddVersionKey "FileDescription" "BoltDM Setup"
VIAddVersionKey "FileVersion" "2.1.19.0"
VIAddVersionKey "ProductVersion" "2.1.19.0"
VIAddVersionKey "LegalCopyright" "Copyright Jahirul Islam"

!include "MUI2.nsh"
!define MUI_ICON "boltdm.ico"
!define MUI_UNICON "boltdm.ico"
!define MUI_ABORTWARNING
!define MUI_FINISHPAGE_RUN "$INSTDIR\BoltDM.exe"
!define MUI_FINISHPAGE_RUN_TEXT "Start BoltDM"
!define MUI_FINISHPAGE_LINK "Open the BoltDM guide"
!define MUI_FINISHPAGE_LINK_LOCATION "$INSTDIR\FIRST-RUN.md"

!insertmacro MUI_PAGE_WELCOME
!insertmacro MUI_PAGE_COMPONENTS
!insertmacro MUI_PAGE_DIRECTORY
!insertmacro MUI_PAGE_INSTFILES
!insertmacro MUI_PAGE_FINISH

!insertmacro MUI_UNPAGE_CONFIRM
!insertmacro MUI_UNPAGE_INSTFILES
!insertmacro MUI_UNPAGE_FINISH

!insertmacro MUI_LANGUAGE "English"

; --------------------------------------------------------------- install

Section "BoltDM" SecApp
  SectionIn RO
  SetOutPath "$INSTDIR"

  ; Close a running BoltDM so its exe can be replaced (upgrade path).
  nsExec::ExecToLog 'taskkill /IM BoltDM.exe /F'
  Sleep 800

  File "..\package-v2119\BoltDM.exe"
  File "..\package-v2119\FIRST-RUN-v2119.md"
  Rename "$INSTDIR\FIRST-RUN-v2119.md" "$INSTDIR\FIRST-RUN.md"

  CreateDirectory "$SMPROGRAMS\BoltDM"
  CreateShortcut "$SMPROGRAMS\BoltDM\BoltDM.lnk" "$INSTDIR\BoltDM.exe"
  CreateShortcut "$DESKTOP\BoltDM.lnk" "$INSTDIR\BoltDM.exe"

  WriteRegStr HKCU "Software\BoltDM" "InstallDir" "$INSTDIR"
  WriteRegStr HKCU "Software\Microsoft\Windows\CurrentVersion\Uninstall\BoltDM" "DisplayName" "BoltDM"
  WriteRegStr HKCU "Software\Microsoft\Windows\CurrentVersion\Uninstall\BoltDM" "DisplayVersion" "${APPVERSION}"
  WriteRegStr HKCU "Software\Microsoft\Windows\CurrentVersion\Uninstall\BoltDM" "Publisher" "Jahirul Islam (Jahirul Studio)"
  WriteRegStr HKCU "Software\Microsoft\Windows\CurrentVersion\Uninstall\BoltDM" "DisplayIcon" "$INSTDIR\BoltDM.exe"
  WriteRegStr HKCU "Software\Microsoft\Windows\CurrentVersion\Uninstall\BoltDM" "InstallLocation" "$INSTDIR"
  WriteRegStr HKCU "Software\Microsoft\Windows\CurrentVersion\Uninstall\BoltDM" "UninstallString" '"$INSTDIR\Uninstall.exe"'
  WriteRegDWORD HKCU "Software\Microsoft\Windows\CurrentVersion\Uninstall\BoltDM" "NoModify" 1
  WriteRegDWORD HKCU "Software\Microsoft\Windows\CurrentVersion\Uninstall\BoltDM" "NoRepair" 1

  WriteUninstaller "$INSTDIR\Uninstall.exe"
SectionEnd

Section "Chrome extension" SecExt
  SetOutPath "$INSTDIR\extension"
  File "boltdm-extension.crx"
  ; Chrome external-extension registration: Chrome offers a one-click
  ; "Add extension" prompt on next start. No Developer mode needed.
  WriteRegStr HKCU "Software\Google\Chrome\Extensions\${EXTID}" "path" "$INSTDIR\extension\boltdm-extension.crx"
  WriteRegStr HKCU "Software\Google\Chrome\Extensions\${EXTID}" "version" "${EXTVER}"
  ; Chrome disables off-store extensions unless allowlisted (item 28).
  ; Write into the first free numeric slot; skip if already present.
  StrCpy $0 1
  allowlist_loop:
    ReadRegStr $1 HKCU "Software\Policies\Google\Chrome\ExtensionInstallAllowlist" "$0"
    StrCmp $1 "${EXTID}" allowlist_done
    StrCmp $1 "" allowlist_write
    IntOp $0 $0 + 1
    IntCmp $0 100 allowlist_done allowlist_loop allowlist_loop
  allowlist_write:
    WriteRegStr HKCU "Software\Policies\Google\Chrome\ExtensionInstallAllowlist" "$0" "${EXTID}"
  allowlist_done:
SectionEnd

Section "Remove Windows warning (trust certificate)" SecCert
  SetOutPath "$INSTDIR"
  File "..\signing\BoltDM-Certificate.cer"
  nsExec::ExecToLog 'certutil -user -addstore -f Root "$INSTDIR\BoltDM-Certificate.cer"'
  nsExec::ExecToLog 'certutil -user -addstore -f TrustedPublisher "$INSTDIR\BoltDM-Certificate.cer"'
SectionEnd

Section "Start with Windows" SecAuto
  WriteRegStr HKCU "Software\Microsoft\Windows\CurrentVersion\Run" "JahirulDM" '"$INSTDIR\BoltDM.exe" --tray'
  ; Clear any "disabled" flag Windows may hold for this entry, or the
  ; Run value exists but never launches.
  DeleteRegValue HKCU "Software\Microsoft\Windows\CurrentVersion\Explorer\StartupApproved\Run" "JahirulDM"
SectionEnd

LangString DESC_SecApp ${LANG_ENGLISH} "BoltDM download manager."
LangString DESC_SecExt ${LANG_ENGLISH} "Adds the BoltDM extension to Chrome (one click in Chrome to confirm)."
LangString DESC_SecCert ${LANG_ENGLISH} "Trusts the BoltDM certificate so Windows stops showing publisher warnings."
LangString DESC_SecAuto ${LANG_ENGLISH} "Runs BoltDM automatically when Windows starts."

!insertmacro MUI_FUNCTION_DESCRIPTION_BEGIN
  !insertmacro MUI_DESCRIPTION_TEXT ${SecApp} $(DESC_SecApp)
  !insertmacro MUI_DESCRIPTION_TEXT ${SecExt} $(DESC_SecExt)
  !insertmacro MUI_DESCRIPTION_TEXT ${SecCert} $(DESC_SecCert)
  !insertmacro MUI_DESCRIPTION_TEXT ${SecAuto} $(DESC_SecAuto)
!insertmacro MUI_FUNCTION_DESCRIPTION_END

; ------------------------------------------------------------- uninstall

Section "Uninstall"
  nsExec::ExecToLog 'taskkill /IM BoltDM.exe /F'
  Sleep 800

  DeleteRegKey HKCU "Software\Google\Chrome\Extensions\${EXTID}"
  ; Remove only our allowlist entry (item 28).
  StrCpy $0 1
  un_allowlist_loop:
    ReadRegStr $1 HKCU "Software\Policies\Google\Chrome\ExtensionInstallAllowlist" "$0"
    StrCmp $1 "${EXTID}" un_allowlist_delete
    StrCmp $1 "" un_allowlist_next
    Goto un_allowlist_next
  un_allowlist_delete:
    DeleteRegValue HKCU "Software\Policies\Google\Chrome\ExtensionInstallAllowlist" "$0"
  un_allowlist_next:
    IntOp $0 $0 + 1
    IntCmp $0 100 un_allowlist_done un_allowlist_loop un_allowlist_loop
  un_allowlist_done:
  DeleteRegValue HKCU "Software\Microsoft\Windows\CurrentVersion\Run" "JahirulDM"
  DeleteRegKey HKCU "Software\Microsoft\Windows\CurrentVersion\Uninstall\BoltDM"
  DeleteRegKey HKCU "Software\BoltDM"

  Delete "$DESKTOP\BoltDM.lnk"
  Delete "$SMPROGRAMS\BoltDM\BoltDM.lnk"
  RMDir "$SMPROGRAMS\BoltDM"

  Delete "$INSTDIR\extension\boltdm-extension.crx"
  RMDir "$INSTDIR\extension"
  Delete "$INSTDIR\BoltDM.exe"
  Delete "$INSTDIR\BoltDM-Certificate.cer"
  Delete "$INSTDIR\FIRST-RUN.md"
  Delete "$INSTDIR\Uninstall.exe"
  RMDir "$INSTDIR"
  ; Settings and downloads in %LOCALAPPDATA%\JahirulDM and the download
  ; folder are kept, like most apps keep user data on uninstall.
SectionEnd
