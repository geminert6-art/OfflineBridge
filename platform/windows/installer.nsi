; Per-user Windows 10/11 x64 installation. No service, network request, admin elevation or autorun.
Unicode true
!include "MUI2.nsh"
!include "x64.nsh"
Name "OfflineBridge"
OutFile "${RESULT}"
RequestExecutionLevel user
SetCompressor /SOLID lzma
InstallDir "$LOCALAPPDATA\Programs\OfflineBridge"
ShowInstDetails show
ShowUninstDetails show
BrandingText "OfflineBridge | Local-first file transfer"
VIProductVersion "${VQUAD}"
VIAddVersionKey /LANG=1033 "ProductName" "OfflineBridge"
VIAddVersionKey /LANG=1033 "ProductVersion" "${VERSION}"
VIAddVersionKey /LANG=1033 "FileVersion" "${VERSION}"
VIAddVersionKey /LANG=1033 "FileDescription" "OfflineBridge per-user installer"
VIAddVersionKey /LANG=1033 "LegalCopyright" "OfflineBridge contributors; Apache License 2.0"
!define MUI_ICON "OfflineBridge.ico"
!define MUI_UNICON "OfflineBridge.ico"
!define MUI_ABORTWARNING
!define MUI_WELCOMEPAGE_TITLE "Install OfflineBridge"
!define MUI_WELCOMEPAGE_TEXT "Send files and synchronize chosen folders directly between your own devices on the same network.$\r$\n$\r$\nThis installs OfflineBridge for your Windows account. It does not add an auto-start service, open firewall rules, or upload your files."
!define MUI_FINISHPAGE_RUN "$INSTDIR\OfflineBridge.exe"
!define MUI_FINISHPAGE_RUN_NOTCHECKED
!insertmacro MUI_PAGE_WELCOME
!insertmacro MUI_PAGE_INSTFILES
!insertmacro MUI_PAGE_FINISH
!insertmacro MUI_UNPAGE_CONFIRM
!insertmacro MUI_UNPAGE_INSTFILES
!insertmacro MUI_LANGUAGE "English"

; Per-user installer must not follow a junction/symbolic-link substitution in its
; own Programs folder or known existing payload paths. Win32 returns -1 for a
; missing path; later normal installation operations enforce write access.
; This is not a defense against a malicious current-user process racing an install.
!macro RejectReparse TARGET FAILURE
  System::Call 'kernel32::GetFileAttributesW(w "${TARGET}") i.r0'
  IntCmp $0 -1 +3
  IntOp $1 $0 & 0x400
  IntCmp $1 0 +1 ${FAILURE} ${FAILURE}
!macroend

!macro GuardOwnedPaths FAILURE
  !insertmacro RejectReparse "$LOCALAPPDATA\Programs" ${FAILURE}
  !insertmacro RejectReparse "$INSTDIR" ${FAILURE}
  !insertmacro RejectReparse "$INSTDIR\.offlinebridge-install" ${FAILURE}
  !insertmacro RejectReparse "$INSTDIR\OfflineBridge.exe" ${FAILURE}
  !insertmacro RejectReparse "$INSTDIR\LICENSE.txt" ${FAILURE}
  !insertmacro RejectReparse "$INSTDIR\NOTICE.txt" ${FAILURE}
  !insertmacro RejectReparse "$INSTDIR\Uninstall.exe" ${FAILURE}
!macroend

Function .onInit
  ${IfNot} ${RunningX64}
    MessageBox MB_ICONSTOP "OfflineBridge requires a 64-bit Windows installation."
    Abort
  ${EndIf}
  SetRegView 64
FunctionEnd

Section "OfflineBridge" SEC_MAIN
  SetShellVarContext current
  ; Ensure /D overrides or an existing lookalike directory cannot cause overwrites.
  StrCpy $INSTDIR "$LOCALAPPDATA\Programs\OfflineBridge"
  !insertmacro GuardOwnedPaths refuse_dir
  IfFileExists "$INSTDIR\*.*" 0 approved_dir
  ClearErrors
  FileOpen $0 "$INSTDIR\.offlinebridge-install" r
  IfErrors refuse_dir
  FileRead $0 $1
  FileClose $0
  StrCmp $1 "OfflineBridge Installer v1" approved_dir refuse_dir
  refuse_dir:
    MessageBox MB_ICONSTOP "OfflineBridge will not overwrite an unrecognized existing directory or follow a linked installation path. Check the existing OfflineBridge installation directory and try again." /SD IDOK
    SetErrorLevel 5
    Abort
  approved_dir:
  SetOutPath "$INSTDIR"
  SetOverwrite try
  ClearErrors
  File "${PAYLOAD}\OfflineBridge.exe"
  IfErrors 0 +3
    MessageBox MB_ICONSTOP "Close the running copy of OfflineBridge and rerun this installer." /SD IDOK
    Abort
  SetOverwrite on
  File "${PAYLOAD}\LICENSE.txt"
  File "${PAYLOAD}\NOTICE.txt"
  FileOpen $0 "$INSTDIR\.offlinebridge-install" w
  FileWrite $0 "OfflineBridge Installer v1"
  FileClose $0
  WriteUninstaller "$INSTDIR\Uninstall.exe"
  CreateShortCut "$SMPROGRAMS\OfflineBridge.lnk" "$INSTDIR\OfflineBridge.exe"
  WriteRegStr HKCU "Software\OfflineBridge\Installer" "InstallPath" "$INSTDIR"
  WriteRegStr HKCU "Software\Microsoft\Windows\CurrentVersion\Uninstall\OfflineBridge" "DisplayName" "OfflineBridge"
  WriteRegStr HKCU "Software\Microsoft\Windows\CurrentVersion\Uninstall\OfflineBridge" "Publisher" "OfflineBridge contributors"
  WriteRegStr HKCU "Software\Microsoft\Windows\CurrentVersion\Uninstall\OfflineBridge" "InstallLocation" "$INSTDIR"
  WriteRegStr HKCU "Software\Microsoft\Windows\CurrentVersion\Uninstall\OfflineBridge" "DisplayIcon" "$INSTDIR\OfflineBridge.exe"
  WriteRegStr HKCU "Software\Microsoft\Windows\CurrentVersion\Uninstall\OfflineBridge" "UninstallString" '"$INSTDIR\Uninstall.exe"'
  WriteRegStr HKCU "Software\Microsoft\Windows\CurrentVersion\Uninstall\OfflineBridge" "QuietUninstallString" '"$INSTDIR\Uninstall.exe" /S'
  WriteRegStr HKCU "Software\Microsoft\Windows\CurrentVersion\Uninstall\OfflineBridge" "DisplayVersion" "${VERSION}"
  WriteRegDWORD HKCU "Software\Microsoft\Windows\CurrentVersion\Uninstall\OfflineBridge" "NoModify" 1
  WriteRegDWORD HKCU "Software\Microsoft\Windows\CurrentVersion\Uninstall\OfflineBridge" "NoRepair" 1
SectionEnd

Section "Uninstall"
  SetRegView 64
  SetShellVarContext current
  ; Deliberately don't recursively remove $INSTDIR or application data.
  ; Only uninstall from the known per-user install, including in silent mode.
  StrCmp $INSTDIR "$LOCALAPPDATA\Programs\OfflineBridge" 0 refuse_remove
  !insertmacro GuardOwnedPaths refuse_remove
  ClearErrors
  FileOpen $0 "$INSTDIR\.offlinebridge-install" r
  IfErrors refuse_remove
  FileRead $0 $1
  FileClose $0
  StrCmp $1 "OfflineBridge Installer v1" 0 refuse_remove
  ClearErrors
  Delete "$INSTDIR\OfflineBridge.exe"
  IfErrors 0 +4
    MessageBox MB_ICONSTOP "Close OfflineBridge, then run uninstall again." /SD IDOK
    SetErrorLevel 5
    Abort
  Delete "$INSTDIR\.offlinebridge-install"
  Delete "$INSTDIR\LICENSE.txt"
  Delete "$INSTDIR\NOTICE.txt"
  Delete "$INSTDIR\Uninstall.exe"
  Delete "$SMPROGRAMS\OfflineBridge.lnk"
  RMDir "$INSTDIR"
  DeleteRegKey HKCU "Software\OfflineBridge\Installer"
  DeleteRegKey /ifempty HKCU "Software\OfflineBridge"
  DeleteRegKey HKCU "Software\Microsoft\Windows\CurrentVersion\Uninstall\OfflineBridge"
  Goto un_done
  refuse_remove:
    SetErrorLevel 5
    MessageBox MB_ICONSTOP "This directory is not recognized as an OfflineBridge installation; no files were removed." /SD IDOK
    Abort
  un_done:
SectionEnd
