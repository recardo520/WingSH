Unicode true
!include "MUI2.nsh"
!include "LogicLib.nsh"
!include "x64.nsh"
!include "WinVer.nsh"
!include "FileFunc.nsh"

Name "WingSH"
OutFile "${OUTPUT}"
RequestExecutionLevel user
InstallDir "$LOCALAPPDATA\Programs\WingSH"
AllowSkipFiles off
SetCompressor /SOLID lzma
SetCompressorDictSize 32
BrandingText "WingSH ${VERSION}"
VIProductVersion "${VERSION}.0"
VIAddVersionKey /LANG=1033 "ProductName" "WingSH"
VIAddVersionKey /LANG=1033 "FileDescription" "WingSH Setup (x64)"
VIAddVersionKey /LANG=1033 "FileVersion" "${VERSION}"
VIAddVersionKey /LANG=1033 "ProductVersion" "${VERSION}"
VIAddVersionKey /LANG=1033 "LegalCopyright" "WingSH contributors"

!define MUI_ICON "${PAYLOAD}/wingsh.ico"
!define MUI_UNICON "${PAYLOAD}/wingsh.ico"
!define MUI_ABORTWARNING
!define MUI_FINISHPAGE_RUN "$INSTDIR\wingsh-desktop.exe"
!define MUI_FINISHPAGE_RUN_TEXT "$(LaunchApp)"
!insertmacro MUI_PAGE_WELCOME
!insertmacro MUI_PAGE_INSTFILES
!insertmacro MUI_PAGE_FINISH
!insertmacro MUI_UNPAGE_CONFIRM
!insertmacro MUI_UNPAGE_INSTFILES
!insertmacro MUI_UNPAGE_FINISH
!insertmacro MUI_LANGUAGE "English"
!insertmacro MUI_LANGUAGE "SimpChinese"

Var InstallerMutex
Var Stage
Var Previous
Var HadPrevious

LangString LaunchApp ${LANG_ENGLISH} "Open WingSH"
LangString LaunchApp ${LANG_SIMPCHINESE} "打开 WingSH"
LangString RequiresWindows ${LANG_ENGLISH} "WingSH requires 64-bit Windows 10 or later."
LangString RequiresWindows ${LANG_SIMPCHINESE} "WingSH 需要 64 位 Windows 10 或更高版本。"
LangString InstallerBusy ${LANG_ENGLISH} "Another WingSH installer or uninstaller is running."
LangString InstallerBusy ${LANG_SIMPCHINESE} "另一个 WingSH 安装或卸载程序正在运行。"
LangString CloseApp ${LANG_ENGLISH} "Please quit WingSH and its CLI/worker processes, then try again. The program files may also be read-only."
LangString CloseApp ${LANG_SIMPCHINESE} "请退出 WingSH 及其 CLI / 模型进程后重试；也请检查程序文件是否只读。"
LangString StageFailed ${LANG_ENGLISH} "Could not prepare the installation files. The existing installation has not been changed."
LangString StageFailed ${LANG_SIMPCHINESE} "无法准备安装文件，现有安装未被修改。"
LangString InstallFailed ${LANG_ENGLISH} "Could not replace the program directory. Check directory permissions and quit WingSH before trying again."
LangString InstallFailed ${LANG_SIMPCHINESE} "无法替换程序目录，请检查目录权限并退出 WingSH 后重试。"
LangString RestoreFailed ${LANG_ENGLISH} "Installation failed and the previous version could not be restored automatically. Your previous files remain at: $Previous"
LangString RestoreFailed ${LANG_SIMPCHINESE} "安装失败且无法自动恢复；原有程序仍保存在：$Previous"
LangString IntegrationFailed ${LANG_ENGLISH} "Program files are installed, but creating the shortcuts or uninstall registration failed. Run the installer again to repair."
LangString IntegrationFailed ${LANG_SIMPCHINESE} "程序已安装，但创建快捷方式或卸载登记失败，请重新运行安装程序修复。"
LangString UninstallFailed ${LANG_ENGLISH} "Some program files could not be removed. Close WingSH and run the uninstaller again."
LangString UninstallFailed ${LANG_SIMPCHINESE} "部分程序文件无法删除，请关闭 WingSH 后重新运行卸载程序。"

!define UNINSTALL_KEY "Software\Microsoft\Windows\CurrentVersion\Uninstall\WingSH"

!macro Initialize INIT_FUNCTION CHECK_FUNCTION
Function ${INIT_FUNCTION}
  SetShellVarContext current
  SetRegView 64
  System::Call 'kernel32::GetUserDefaultUILanguage() i .r0'
  IntOp $0 $0 & 0x3ff
  StrCpy $LANGUAGE ${LANG_ENGLISH}
  ${If} $0 == 4
    StrCpy $LANGUAGE ${LANG_SIMPCHINESE}
  ${EndIf}
  ${IfNot} ${RunningX64}
  ${OrIfNot} ${AtLeastWin10}
    MessageBox MB_OK|MB_ICONSTOP "$(RequiresWindows)" /SD IDOK
    Abort
  ${EndIf}
  ${GetParameters} $R0
  ${GetOptions} $R0 "/WAITPID=" $R1
  ${If} $R1 != ""
    System::Call 'kernel32::OpenProcess(i 0x00100000, i 0, i $R1) p .r2'
    ${If} $2 != 0
      System::Call 'kernel32::WaitForSingleObject(p $2, i 30000) i .r3'
      System::Call 'kernel32::CloseHandle(p $2)'
      ${If} $3 != 0
        MessageBox MB_OK|MB_ICONSTOP "$(CloseApp)" /SD IDOK
        Abort
      ${EndIf}
    ${EndIf}
  ${EndIf}
  System::Call 'kernel32::CreateMutexW(p 0, i 0, w "Local\WingSH-Installer") p .r0 ?e'
  Pop $1
  StrCpy $InstallerMutex $0
  ${If} $InstallerMutex == 0
  ${OrIf} $1 == 183
    MessageBox MB_OK|MB_ICONSTOP "$(InstallerBusy)" /SD IDOK
    Abort
  ${EndIf}
FunctionEnd

; Exclusive write access rejects running/locked binaries before changing files.
Function ${CHECK_FUNCTION}
  !insertmacro CheckExecutable "wingsh-desktop.exe"
  !insertmacro CheckExecutable "wingsh.exe"
  !insertmacro CheckExecutable "wingsh-privacy-worker.exe"
FunctionEnd
!macroend

!macro CheckExecutable NAME
  ${If} ${FileExists} "$INSTDIR\${NAME}"
    System::Call 'kernel32::CreateFileW(w "$INSTDIR\${NAME}", i 0x40000000, i 0, p 0, i 3, i 0x80, p 0) p .r0'
    ${If} $0 == -1
      MessageBox MB_OK|MB_ICONSTOP "$(CloseApp)" /SD IDOK
      Abort
    ${EndIf}
    System::Call 'kernel32::CloseHandle(p r0)'
  ${EndIf}
!macroend

!insertmacro Initialize ".onInit" "EnsureStopped"
!insertmacro Initialize "un.onInit" "un.EnsureStopped"

; Only application-owned files are removed. User configuration, keys and Skills
; live outside the program directory and remain available after uninstalling.
!macro RemoveProgramFiles DIRECTORY
  Delete "${DIRECTORY}\wingsh-desktop.exe"
  Delete "${DIRECTORY}\wingsh.exe"
  Delete "${DIRECTORY}\wingsh-privacy-worker.exe"
  Delete "${DIRECTORY}\wingsh.ico"
  Delete "${DIRECTORY}\THIRD_PARTY_NOTICES.txt"
  Delete "${DIRECTORY}\uninstall.exe"
  RMDir "${DIRECTORY}"
!macroend

Section "WingSH" Main
  StrCpy $INSTDIR "$LOCALAPPDATA\Programs\WingSH"
  Call EnsureStopped
  ClearErrors
  CreateDirectory "$LOCALAPPDATA\Programs"
  GetTempFileName $Stage "$LOCALAPPDATA\Programs"
  Delete "$Stage"
  CreateDirectory "$Stage"
  IfErrors stage_failed
  StrCpy $Previous "$Stage.previous"
  SetOutPath "$Stage"
  File "${PAYLOAD}/wingsh-desktop.exe"
  File "${PAYLOAD}/wingsh.exe"
  File "${PAYLOAD}/wingsh-privacy-worker.exe"
  File "${PAYLOAD}/wingsh.ico"
  File "${PAYLOAD}/THIRD_PARTY_NOTICES.txt"
  WriteUninstaller "$Stage\uninstall.exe"
  IfErrors stage_failed
  ; Leave the staging directory before renaming it on Windows.
  SetOutPath "$LOCALAPPDATA\Programs"
  StrCpy $HadPrevious 0
  ${If} ${FileExists} "$INSTDIR\*.*"
    ClearErrors
    Rename "$INSTDIR" "$Previous"
    IfErrors stage_failed
    StrCpy $HadPrevious 1
  ${EndIf}
  ClearErrors
  Rename "$Stage" "$INSTDIR"
  IfErrors restore

  SetOutPath "$INSTDIR"
  ClearErrors
  CreateShortcut "$SMPROGRAMS\WingSH.lnk" "$INSTDIR\wingsh-desktop.exe" "" "$INSTDIR\wingsh-desktop.exe" 0
  CreateShortcut "$DESKTOP\WingSH.lnk" "$INSTDIR\wingsh-desktop.exe" "" "$INSTDIR\wingsh-desktop.exe" 0
  WriteRegStr HKCU "${UNINSTALL_KEY}" "DisplayName" "WingSH"
  WriteRegStr HKCU "${UNINSTALL_KEY}" "DisplayVersion" "${VERSION}"
  WriteRegStr HKCU "${UNINSTALL_KEY}" "DisplayIcon" "$INSTDIR\wingsh-desktop.exe,0"
  WriteRegStr HKCU "${UNINSTALL_KEY}" "InstallLocation" "$INSTDIR"
  WriteRegStr HKCU "${UNINSTALL_KEY}" "UninstallString" '$\"$INSTDIR\uninstall.exe$\"'
  WriteRegStr HKCU "${UNINSTALL_KEY}" "QuietUninstallString" '$\"$INSTDIR\uninstall.exe$\" /S'
  WriteRegDWORD HKCU "${UNINSTALL_KEY}" "NoModify" 1
  WriteRegDWORD HKCU "${UNINSTALL_KEY}" "NoRepair" 1
  IfErrors integration_failed
  ${If} $HadPrevious == 1
    !insertmacro RemoveProgramFiles "$Previous"
  ${EndIf}
  Goto done

restore:
  ${If} $HadPrevious == 1
    ClearErrors
    Rename "$Previous" "$INSTDIR"
    IfErrors restore_failed
  ${EndIf}
  !insertmacro RemoveProgramFiles "$Stage"
  MessageBox MB_OK|MB_ICONSTOP "$(InstallFailed)" /SD IDOK
  Abort
restore_failed:
  MessageBox MB_OK|MB_ICONSTOP "$(RestoreFailed)" /SD IDOK
  Abort
stage_failed:
  SetOutPath "$TEMP"
  ${If} $Stage != ""
    !insertmacro RemoveProgramFiles "$Stage"
  ${EndIf}
  MessageBox MB_OK|MB_ICONSTOP "$(StageFailed)" /SD IDOK
  Abort
integration_failed:
  MessageBox MB_OK|MB_ICONSTOP "$(IntegrationFailed)" /SD IDOK
  Abort
done:
SectionEnd

Section "Uninstall"
  Call un.EnsureStopped
  SetOutPath "$TEMP"
  ClearErrors
  ; Keep the uninstaller and registration available if removal fails.
  Delete "$INSTDIR\wingsh-desktop.exe"
  Delete "$INSTDIR\wingsh.exe"
  Delete "$INSTDIR\wingsh-privacy-worker.exe"
  Delete "$INSTDIR\wingsh.ico"
  Delete "$INSTDIR\THIRD_PARTY_NOTICES.txt"
  IfErrors uninstall_failed
  Delete "$SMPROGRAMS\WingSH.lnk"
  Delete "$DESKTOP\WingSH.lnk"
  DeleteRegKey HKCU "${UNINSTALL_KEY}"
  IfErrors uninstall_failed
  Delete "$INSTDIR\uninstall.exe"
  RMDir "$INSTDIR"
  Goto uninstall_done
uninstall_failed:
  MessageBox MB_OK|MB_ICONSTOP "$(UninstallFailed)" /SD IDOK
  Abort
uninstall_done:
SectionEnd
