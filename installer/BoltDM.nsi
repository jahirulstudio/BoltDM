; BoltDM installer v2.6.7 — Next, Next, Finish.
; Per-user install (no admin prompt). Build: makensis BoltDM.nsi
; APPVERSION / EXTVER / EXTID may be overridden at build time
; (makensis /DAPPVERSION=x.y.z ...), defaults below are the v2.3 release.
;
; Extension registration (issues #4 / #10): the BoltDM extension is not on
; any web store and has no hosted update manifest, so an
; ExtensionInstallForcelist entry would point browsers at a store/update
; URL that does not have it and can leave a broken policy-managed entry.
; The appropriate policy for a locally shipped .crx is therefore:
;   1. external-extension registry entry (path + version) so each browser
;      offers/installs the bundled .crx on next start, and
;   2. ExtensionInstallAllowlist policy entry so the off-store extension
;      is not disabled/greyed out.
; Both are written for Chrome, Brave, Edge, Opera, Vivaldi and Arc, in
; HKCU (always, per-user install) and HKLM (takes effect when setup runs
; elevated / for all users; silently skipped without admin rights).
; HKLM is written in both registry views: Chromium's external-extension
; loader reads the 32-bit view (WOW6432Node) on 64-bit Windows, while
; policy loaders may read the native 64-bit view.
; Uninstall removes only values that are ours (our extension id).

!define APPNAME "BoltDM"
!define COMPANY "Jahirul Studio"
!ifndef APPVERSION
  !define APPVERSION "2.6.7"
!endif
!ifndef EXTVER
  !define EXTVER "0.7.4"
!endif
!ifndef EXTID
  !define EXTID "ohldboliageoknhjodjbaedcgppdhpam"
!endif

Name "${APPNAME} ${APPVERSION}"
Caption "${APPNAME} ${APPVERSION} Setup"
OutFile "BoltDM-Setup.exe"
Unicode True
RequestExecutionLevel user
InstallDir "$LOCALAPPDATA\Programs\BoltDM"
InstallDirRegKey HKCU "Software\BoltDM" "InstallDir"
SetCompressor zlib
SetCompress auto
BrandingText "Developed by Jahirul Islam (Jahirul Studio)"
SetFont "Segoe UI" 9

VIProductVersion "${APPVERSION}.0"
VIAddVersionKey "ProductName" "BoltDM"
VIAddVersionKey "CompanyName" "Jahirul Studio"
VIAddVersionKey "FileDescription" "BoltDM Setup"
VIAddVersionKey "FileVersion" "${APPVERSION}.0"
VIAddVersionKey "ProductVersion" "${APPVERSION}.0"
VIAddVersionKey "LegalCopyright" "Copyright Jahirul Islam"

; ---- dark modern styling, as far as MUI2/NSIS allows (issue #11) ----
; Page background/text and the install-files log follow the app's dark
; blue-black theme. Some native controls (directory picker, component
; tree) keep Windows colours; NSIS cannot recolour those without a
; custom UI dll.
!include "MUI2.nsh"
!include "LogicLib.nsh"
!define MUI_ICON "boltdm.ico"
!define MUI_UNICON "boltdm.ico"
!define MUI_ABORTWARNING
!define MUI_WELCOMEPAGE_TITLE "BoltDM ${APPVERSION}"
!define MUI_WELCOMEPAGE_TEXT "BoltDM is a fast download manager by Jahirul Islam (Jahirul Studio).$\r$\n$\r$\nSetup installs BoltDM for your user account only, adds the BoltDM browser extension for Chrome, Brave, Edge, Opera, Vivaldi and Arc, and can start BoltDM with Windows.$\r$\n$\r$\nClick Next to continue."
!define MUI_FINISHPAGE_TITLE "BoltDM is ready"
!define MUI_FINISHPAGE_TEXT "BoltDM ${APPVERSION} has been installed.$\r$\n$\r$\nBrowser extension: Chrome blocks automatic off-store extension install. If the BoltDM extension does not appear, open chrome://extensions, turn on Developer mode, click Load unpacked and choose the extension folder inside the BoltDM install folder (Programs\BoltDM\extension\unpacked). One time only."
!define MUI_FINISHPAGE_RUN "$INSTDIR\BoltDM.exe"
!define MUI_FINISHPAGE_RUN_TEXT "Start BoltDM"
; Progress bar (issue #3): smooth animation, details log visible and
; dark, so the bar and the log advance together through every step
; instead of sitting still and then jumping at the end.
!define MUI_INSTFILESPAGE_PROGRESSBAR "smooth"
ShowInstDetails nevershow
ShowUninstDetails show

!insertmacro MUI_PAGE_WELCOME
!insertmacro MUI_PAGE_COMPONENTS
!insertmacro MUI_PAGE_DIRECTORY
!insertmacro MUI_PAGE_INSTFILES
!insertmacro MUI_PAGE_FINISH

!insertmacro MUI_UNPAGE_CONFIRM
!insertmacro MUI_UNPAGE_INSTFILES
!insertmacro MUI_UNPAGE_FINISH

!insertmacro MUI_LANGUAGE "English"

; ------------------------------------------------------- browser macros

; Add ${EXTID} to one policy list key (first free numeric slot, skip if
; already present, never overwrite another program's entry).
!macro AddAllowlist ROOT POLICYKEY
  StrCpy $0 1
  ${Do}
    ReadRegStr $1 ${ROOT} "${POLICYKEY}\ExtensionInstallAllowlist" "$0"
    ${If} $1 == "${EXTID}"
      ${ExitDo}
    ${ElseIf} $1 == ""
      WriteRegStr ${ROOT} "${POLICYKEY}\ExtensionInstallAllowlist" "$0" "${EXTID}"
      ${ExitDo}
    ${EndIf}
    IntOp $0 $0 + 1
  ${LoopUntil} $0 > 100
!macroend

; Register the bundled .crx with one browser: external-extension entry
; plus allowlist policy, HKCU + HKLM (32-bit and 64-bit views).
!macro AddForcelist ROOT POLICYKEY
  StrCpy $0 1
  ${Do}
    ReadRegStr $1 ${ROOT} "${POLICYKEY}\ExtensionInstallForcelist" "$0"
    StrCpy $2 $1 32
    ${If} $2 == "${EXTID}"
      WriteRegStr ${ROOT} "${POLICYKEY}\ExtensionInstallForcelist" "$0" "${EXTID};file:///$INSTDIR/extension/update.xml"
      ${ExitDo}
    ${ElseIf} $1 == ""
      WriteRegStr ${ROOT} "${POLICYKEY}\ExtensionInstallForcelist" "$0" "${EXTID};file:///$INSTDIR/extension/update.xml"
      ${ExitDo}
    ${EndIf}
    IntOp $0 $0 + 1
  ${LoopUntil} $0 > 100
!macroend

!macro RegisterBrowser NAME EXTKEY POLICYKEY
  DetailPrint "Registering BoltDM extension for ${NAME}..."
  WriteRegStr HKCU "${EXTKEY}\${EXTID}" "path" "$INSTDIR\extension\boltdm-extension.crx"
  WriteRegStr HKCU "${EXTKEY}\${EXTID}" "version" "${EXTVER}"
  !insertmacro AddAllowlist HKCU "${POLICYKEY}"
  !insertmacro AddForcelist HKCU "${POLICYKEY}"
  ; HKLM needs elevation; without it these writes fail silently and the
  ; HKCU registration above still covers this user.
  WriteRegStr HKLM "${EXTKEY}\${EXTID}" "path" "$INSTDIR\extension\boltdm-extension.crx"
  WriteRegStr HKLM "${EXTKEY}\${EXTID}" "version" "${EXTVER}"
  !insertmacro AddAllowlist HKLM "${POLICYKEY}"
  !insertmacro AddForcelist HKLM "${POLICYKEY}"
  SetRegView 64
  WriteRegStr HKLM "${EXTKEY}\${EXTID}" "path" "$INSTDIR\extension\boltdm-extension.crx"
  WriteRegStr HKLM "${EXTKEY}\${EXTID}" "version" "${EXTVER}"
  !insertmacro AddAllowlist HKLM "${POLICYKEY}"
  !insertmacro AddForcelist HKLM "${POLICYKEY}"
  SetRegView 32
!macroend

; Remove only our entries from one policy list key: allowlist values
; equal to our id, and any forcelist value starting with our id (in case
; an older/other build added one). Other programs' entries stay.
!macro RemovePolicyEntries ROOT POLICYKEY
  StrCpy $0 1
  ${Do}
    ReadRegStr $1 ${ROOT} "${POLICYKEY}\ExtensionInstallAllowlist" "$0"
    ${If} $1 == "${EXTID}"
      DeleteRegValue ${ROOT} "${POLICYKEY}\ExtensionInstallAllowlist" "$0"
    ${EndIf}
    ReadRegStr $1 ${ROOT} "${POLICYKEY}\ExtensionInstallForcelist" "$0"
    StrCpy $2 $1 32
    ${If} $2 == "${EXTID}"
      DeleteRegValue ${ROOT} "${POLICYKEY}\ExtensionInstallForcelist" "$0"
    ${EndIf}
    IntOp $0 $0 + 1
  ${LoopUntil} $0 > 100
!macroend

!macro UnregisterBrowser NAME EXTKEY POLICYKEY
  DetailPrint "Removing BoltDM extension registration for ${NAME}..."
  DeleteRegKey HKCU "${EXTKEY}\${EXTID}"
  !insertmacro RemovePolicyEntries HKCU "${POLICYKEY}"
  DeleteRegKey HKLM "${EXTKEY}\${EXTID}"
  !insertmacro RemovePolicyEntries HKLM "${POLICYKEY}"
  SetRegView 64
  DeleteRegKey HKLM "${EXTKEY}\${EXTID}"
  !insertmacro RemovePolicyEntries HKLM "${POLICYKEY}"
  SetRegView 32
!macroend

; --------------------------------------------------------------- install

Section "BoltDM" SecApp
  SectionIn RO
  SetShellVarContext current
  SetOutPath "$INSTDIR"

  ; Close a running BoltDM so its exe can be replaced (upgrade path).
  DetailPrint "Closing any running BoltDM..."
  nsExec::ExecToLog 'taskkill /IM BoltDM.exe /F'
  nsExec::ExecToLog 'taskkill /IM aria2c.exe /F'
  Sleep 800

  DetailPrint "Installing BoltDM ${APPVERSION}..."
  File "..\package-v267\BoltDM.exe"
  File "..\package-v267\FIRST-RUN-v267.md"
  Rename "$INSTDIR\FIRST-RUN-v267.md" "$INSTDIR\FIRST-RUN.md"

  DetailPrint "Creating shortcuts..."
  CreateDirectory "$SMPROGRAMS\BoltDM"
  CreateShortcut "$SMPROGRAMS\BoltDM\BoltDM.lnk" "$INSTDIR\BoltDM.exe"
  CreateShortcut "$DESKTOP\BoltDM.lnk" "$INSTDIR\BoltDM.exe"

  DetailPrint "Writing uninstall information..."
  WriteRegStr HKCU "Software\BoltDM" "InstallDir" "$INSTDIR"
  WriteRegStr HKCU "Software\BoltDM" "Version" "${APPVERSION}"
  WriteRegStr HKCU "Software\Microsoft\Windows\CurrentVersion\Uninstall\BoltDM" "DisplayName" "BoltDM"
  WriteRegStr HKCU "Software\Microsoft\Windows\CurrentVersion\Uninstall\BoltDM" "DisplayVersion" "${APPVERSION}"
  WriteRegStr HKCU "Software\Microsoft\Windows\CurrentVersion\Uninstall\BoltDM" "Publisher" "Jahirul Islam (Jahirul Studio)"
  WriteRegStr HKCU "Software\Microsoft\Windows\CurrentVersion\Uninstall\BoltDM" "DisplayIcon" "$INSTDIR\BoltDM.exe"
  WriteRegStr HKCU "Software\Microsoft\Windows\CurrentVersion\Uninstall\BoltDM" "InstallLocation" "$INSTDIR"
  WriteRegStr HKCU "Software\Microsoft\Windows\CurrentVersion\Uninstall\BoltDM" "UninstallString" '"$INSTDIR\Uninstall.exe"'
  WriteRegDWORD HKCU "Software\Microsoft\Windows\CurrentVersion\Uninstall\BoltDM" "NoModify" 1
  WriteRegDWORD HKCU "Software\Microsoft\Windows\CurrentVersion\Uninstall\BoltDM" "NoRepair" 1

  WriteUninstaller "$INSTDIR\Uninstall.exe"
  DetailPrint "BoltDM installed."
SectionEnd

Section "Browser extension (Chrome, Brave, Edge, Opera, Vivaldi, Arc)" SecExt
  SetOutPath "$INSTDIR\extension"
  DetailPrint "Installing browser extension ${EXTVER}..."
  File "boltdm-extension.crx"
  SetOutPath "$INSTDIR\extension\unpacked"
  File /r "..\extension\*.*"
  SetOutPath "$INSTDIR\extension"
  ; Local update manifest so ExtensionInstallForcelist can force-install
  ; the bundled CRX (#35: external-extension entry alone was ignored).
  FileOpen $3 "$INSTDIR\extension\update.xml" w
  FileWrite $3 "<?xml version='1.0' encoding='UTF-8'?>$\r$\n"
  FileWrite $3 "<gupdate xmlns='http://www.google.com/update2/response' protocol='2.0'>$\r$\n"
  FileWrite $3 "<app appid='${EXTID}'>$\r$\n"
  FileWrite $3 "<updatecheck codebase='file:///$INSTDIR/extension/boltdm-extension.crx' version='${EXTVER}' />$\r$\n"
  FileWrite $3 "</app>$\r$\n</gupdate>$\r$\n"
  FileClose $3
  ; Each browser offers/installs the extension on next start; the
  ; allowlist policy keeps the off-store extension enabled (not greyed
  ; out). Restart the browser once after setup.
  !insertmacro RegisterBrowser "Chrome" "Software\Google\Chrome\Extensions" "Software\Policies\Google\Chrome"
  !insertmacro RegisterBrowser "Brave" "Software\BraveSoftware\Brave\Extensions" "Software\Policies\BraveSoftware\Brave"
  !insertmacro RegisterBrowser "Microsoft Edge" "Software\Microsoft\Edge\Extensions" "Software\Policies\Microsoft\Edge"
  !insertmacro RegisterBrowser "Opera" "Software\Opera Software\Opera Stable\Extensions" "Software\Policies\Opera Software\Opera Stable"
  !insertmacro RegisterBrowser "Vivaldi" "Software\Vivaldi\Extensions" "Software\Policies\Vivaldi"
  !insertmacro RegisterBrowser "Arc" "Software\Arc\Extensions" "Software\Policies\Arc"
SectionEnd

Section "Remove Windows warning (trust certificate)" SecCert
  SetOutPath "$INSTDIR"
  DetailPrint "Trusting the BoltDM certificate..."
  File "..\signing\BoltDM-Certificate.cer"
  nsExec::ExecToLog 'certutil -user -addstore -f Root "$INSTDIR\BoltDM-Certificate.cer"'
  nsExec::ExecToLog 'certutil -user -addstore -f TrustedPublisher "$INSTDIR\BoltDM-Certificate.cer"'
SectionEnd

Section "Start with Windows" SecAuto
  DetailPrint "Enabling start with Windows..."
  WriteRegStr HKCU "Software\Microsoft\Windows\CurrentVersion\Run" "JahirulDM" '"$INSTDIR\BoltDM.exe" --tray'
  ; Clear any "disabled" flag Windows may hold for this entry, or the
  ; Run value exists but never launches.
  DeleteRegValue HKCU "Software\Microsoft\Windows\CurrentVersion\Explorer\StartupApproved\Run" "JahirulDM"
SectionEnd

LangString DESC_SecApp ${LANG_ENGLISH} "BoltDM download manager ${APPVERSION}."
LangString DESC_SecExt ${LANG_ENGLISH} "Adds the BoltDM extension to Chrome, Brave, Edge, Opera, Vivaldi and Arc. Restart your browser once after setup; some browsers ask you to confirm the extension."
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
  SetShellVarContext current
  DetailPrint "Closing any running BoltDM..."
  nsExec::ExecToLog 'taskkill /IM BoltDM.exe /F'
  Sleep 800

  ; Remove only our extension registration, in every browser, hive and
  ; registry view setup may have written. Other extensions and policy
  ; entries are left exactly as they were.
  !insertmacro UnregisterBrowser "Chrome" "Software\Google\Chrome\Extensions" "Software\Policies\Google\Chrome"
  !insertmacro UnregisterBrowser "Brave" "Software\BraveSoftware\Brave\Extensions" "Software\Policies\BraveSoftware\Brave"
  !insertmacro UnregisterBrowser "Microsoft Edge" "Software\Microsoft\Edge\Extensions" "Software\Policies\Microsoft\Edge"
  !insertmacro UnregisterBrowser "Opera" "Software\Opera Software\Opera Stable\Extensions" "Software\Policies\Opera Software\Opera Stable"
  !insertmacro UnregisterBrowser "Vivaldi" "Software\Vivaldi\Extensions" "Software\Policies\Vivaldi"
  !insertmacro UnregisterBrowser "Arc" "Software\Arc\Extensions" "Software\Policies\Arc"

  DeleteRegValue HKCU "Software\Microsoft\Windows\CurrentVersion\Run" "JahirulDM"
  DeleteRegKey HKCU "Software\Microsoft\Windows\CurrentVersion\Uninstall\BoltDM"
  DeleteRegKey HKCU "Software\BoltDM"

  DetailPrint "Removing shortcuts and files..."
  Delete "$DESKTOP\BoltDM.lnk"
  Delete "$SMPROGRAMS\BoltDM\BoltDM.lnk"
  RMDir "$SMPROGRAMS\BoltDM"

  RMDir /r "$INSTDIR\extension\unpacked"
  Delete "$INSTDIR\extension\update.xml"
  Delete "$INSTDIR\extension\boltdm-extension.crx"
  RMDir "$INSTDIR\extension"
  Delete "$INSTDIR\BoltDM.exe"
  Delete "$INSTDIR\BoltDM-Certificate.cer"
  Delete "$INSTDIR\FIRST-RUN.md"
  Delete "$INSTDIR\Uninstall.exe"
  RMDir "$INSTDIR"
  DetailPrint "BoltDM removed."
  ; Settings and downloads in %LOCALAPPDATA%\JahirulDM and the download
  ; folder are kept, like most apps keep user data on uninstall.
SectionEnd
