; Builds hall-monitor-setup.exe with NSIS. The setup installs the drivers that Hall Monitor needs,
; leads to the calibration, and runs Hall Monitor in the background as a service.
;
; First, hall-monitor.exe has to be in the main folder, and the files from drivers.sha256 have to
; be here. The workflow "Release" shows where they come from.

Unicode true
SetCompressor /SOLID lzma
RequestExecutionLevel admin
ManifestDPIAware true
ManifestSupportedOS Win10

!include LogicLib.nsh
!include MUI2.nsh
!include nsDialogs.nsh
!include WinVer.nsh
!include x64.nsh

!ifndef VERSION
	!define VERSION "0.0.0"
!endif
!define SERVICE "HallMonitor"
!define PAGE "http://127.0.0.1:4255"
!define PROJECT "https://github.com/Highfly-Kelevra/hall-monitor"
!define UNINSTALL "Software\Microsoft\Windows\CurrentVersion\Uninstall\Hall Monitor"

; The service has all rights, so other users must not be able to change what it reads. That is why
; its files are not in one of the usual folders for settings.
!define DATA "$INSTDIR\data"
!define CALIBRATION "${DATA}\????-????.json" ; one file for each model of controller

Name "Hall Monitor"
OutFile "..\hall-monitor-setup.exe"
InstallDir "$PROGRAMFILES64\Hall Monitor"
BrandingText "Hall Monitor ${VERSION}"
AutoCloseWindow true

!define MUI_ICON "icon.ico"
!define MUI_UNICON "icon.ico"
!define MUI_COMPONENTSPAGE_NODESC
!define MUI_COMPONENTSPAGE_TEXT_TOP "Hall Monitor gives games a corrected version of your controller. It needs two drivers for that. The calibration starts right away, while they are being installed."
!insertmacro MUI_PAGE_COMPONENTS
!insertmacro MUI_PAGE_INSTFILES
Page custom WaitForCalibration
!insertmacro MUI_UNPAGE_CONFIRM
!insertmacro MUI_UNPAGE_INSTFILES
!insertmacro MUI_LANGUAGE "English"

; Runs a tool of Windows without a window. The exit code is in $0 afterwards. Sysnative is the name
; under which a program for 32 bits, like this one, finds the tools for 64 bits.
!macro Run Command
	nsExec::ExecToLog '$WINDIR\Sysnative\${Command}'
	Pop $0
!macroend
!define Run "!insertmacro Run"

; Installs a driver without asking anything.
!macro InstallDriver Name File
	DetailPrint "Installing ${Name}..."
	SetOutPath "$PLUGINSDIR"
	File "${File}"
	ExecWait '"$PLUGINSDIR\${File}" /exenoui /qn /norestart' $0
	${If} $0 != 0
	${AndIf} $0 != 3010 ; it needs a restart
		MessageBox MB_OK|MB_ICONEXCLAMATION "${Name} could not be installed (error $0)." /SD IDOK
	${EndIf}
!macroend

Section "Hall Monitor, the program" MAIN
	SectionIn RO
	; An older version has to let go of its file first.
	${Run} 'net.exe stop ${SERVICE}'
	Sleep 500

	SetOutPath "$INSTDIR"
	File "..\hall-monitor.exe"
	File "..\LICENSE"
	File "licenses.txt"
	File "icon.ico"
	WriteUninstaller "$INSTDIR\uninstall.exe"

	StrCpy $1 'binPath= "\"$INSTDIR\hall-monitor.exe\" -background -data \"${DATA}\"" start= auto DisplayName= "Hall Monitor"'
	${Run} 'sc.exe create ${SERVICE} $1'
	${If} $0 != 0 ; it is already there
		${Run} 'sc.exe config ${SERVICE} $1'
	${EndIf}
	${Run} 'sc.exe description ${SERVICE} "Corrects the sticks of the controller for games."'
	${Run} 'sc.exe failure ${SERVICE} reset= 3600 actions= restart/1000/restart/5000/restart/10000'
	${Run} 'net.exe start ${SERVICE}'

	WriteINIStr "$SMPROGRAMS\Hall Monitor.url" "InternetShortcut" "URL" "${PAGE}"
	WriteINIStr "$SMPROGRAMS\Hall Monitor.url" "InternetShortcut" "IconFile" "$INSTDIR\icon.ico"
	WriteINIStr "$SMPROGRAMS\Hall Monitor.url" "InternetShortcut" "IconIndex" "0"

	WriteRegStr HKLM "${UNINSTALL}" "DisplayName" "Hall Monitor"
	WriteRegStr HKLM "${UNINSTALL}" "DisplayVersion" "${VERSION}"
	WriteRegStr HKLM "${UNINSTALL}" "DisplayIcon" "$INSTDIR\icon.ico"
	WriteRegStr HKLM "${UNINSTALL}" "Publisher" "Highfly-Kelevra"
	WriteRegStr HKLM "${UNINSTALL}" "URLInfoAbout" "${PROJECT}"
	WriteRegStr HKLM "${UNINSTALL}" "UninstallString" '"$INSTDIR\uninstall.exe"'
	WriteRegStr HKLM "${UNINSTALL}" "QuietUninstallString" '"$INSTDIR\uninstall.exe" /S'
	WriteRegDWORD HKLM "${UNINSTALL}" "NoModify" 1
	WriteRegDWORD HKLM "${UNINSTALL}" "NoRepair" 1

	; Measuring works without the drivers, so nobody has to wait for them.
	${IfNot} ${Silent}
	${AndIfNot} ${FileExists} "${CALIBRATION}"
		Call OpenPage
	${EndIf}
SectionEnd

Section "ViGEmBus, creates the corrected controller" VIGEMBUS
	!insertmacro InstallDriver "ViGEmBus" "ViGEmBus_1.22.0_x64_x86_arm64.exe"
SectionEnd

Section "HidHide, hides the original one from games" HIDHIDE
	!insertmacro InstallDriver "HidHide" "HidHide_1.5.230_x64.exe"
SectionEnd

Section Uninstall
	SetRegView 64
	SetShellVarContext all
	; At its end, the service shows the original controller to games again.
	${Run} 'net.exe stop ${SERVICE}'
	${Run} 'sc.exe delete ${SERVICE}'
	Sleep 500
	Delete "$SMPROGRAMS\Hall Monitor.url"
	RMDir /r "${DATA}"
	Delete "$INSTDIR\hall-monitor.exe"
	Delete "$INSTDIR\LICENSE"
	Delete "$INSTDIR\licenses.txt"
	Delete "$INSTDIR\icon.ico"
	Delete "$INSTDIR\uninstall.exe"
	RMDir "$INSTDIR"
	DeleteRegKey HKLM "${UNINSTALL}"
	MessageBox MB_OK|MB_ICONINFORMATION "The drivers ViGEmBus and HidHide stay, because other programs may use them. If you don't need them anymore, remove them in the Windows settings." /SD IDOK
SectionEnd

; Leaves out a driver that is already there.
!macro SkipIfInstalled Service Section
	ReadRegStr $0 HKLM "SYSTEM\CurrentControlSet\Services\${Service}" "ImagePath"
	${If} $0 != ""
		SectionSetText ${Section} "${Service} (already installed)"
		SectionSetFlags ${Section} ${SF_RO}
	${EndIf}
!macroend

Function .onInit
	${IfNot} ${AtLeastWin10}
	${OrIfNot} ${IsNativeAMD64}
		MessageBox MB_OK|MB_ICONSTOP "Hall Monitor needs Windows 10 or 11 on a computer with an x64 processor." /SD IDOK
		Abort
	${EndIf}
	SetRegView 64
	SetShellVarContext all
	InitPluginsDir
	!insertmacro SkipIfInstalled "ViGEmBus" ${VIGEMBUS}
	!insertmacro SkipIfInstalled "HidHide" ${HIDHIDE}
FunctionEnd

; The Explorer opens the page without the rights of an administrator.
Function OpenPage
	Exec '"$WINDIR\explorer.exe" "${PAGE}"'
FunctionEnd

Function WaitForCalibration
	${If} ${FileExists} "${CALIBRATION}"
		Abort ; there is nothing to wait for
	${EndIf}
	!insertmacro MUI_HEADER_TEXT "Calibration" "Everything is installed. Only the calibration is missing."
	nsDialogs::Create 1018
	Pop $0
	${NSD_CreateLabel} 0 0 100% 36u "Press Calibrate on the page in your browser and follow the steps. It takes about a minute. This window continues by itself when you are done."
	Pop $0
	${NSD_CreateButton} 0 44u 40% 18u "Open the page again"
	Pop $0
	${NSD_OnClick} $0 OpenPage
	GetDlgItem $0 $HWNDPARENT 1
	SendMessage $0 ${WM_SETTEXT} 0 "STR:Skip"
	${NSD_CreateTimer} ContinueAfterCalibration 500
	nsDialogs::Show
	${NSD_KillTimer} ContinueAfterCalibration
FunctionEnd

Function ContinueAfterCalibration
	${If} ${FileExists} "${CALIBRATION}"
		${NSD_KillTimer} ContinueAfterCalibration
		SendMessage $HWNDPARENT ${WM_COMMAND} 1 0 ; presses the button
	${EndIf}
FunctionEnd

Function .onInstSuccess
	; On an ROG Ally, Armoury Crate takes the corrected controller for an external one.
	ReadRegStr $0 HKLM "HARDWARE\DESCRIPTION\System\BIOS" "SystemProductName"
	StrCpy $1 $0 8
	StrCpy $2 $0 13
	StrCpy $3 ""
	${If} $1 == "ROG Ally"
	${OrIf} $2 == "ROG Xbox Ally"
		StrCpy $3 "$\r$\n$\r$\nIf Armoury Crate asks about an external controller, keep the built-in one switched on. Hall Monitor needs it."
	${EndIf}
	MessageBox MB_YESNO|MB_ICONQUESTION|MB_TOPMOST|MB_SETFOREGROUND "Windows should restart once, so that Steam and games only see the corrected controller. After that, Hall Monitor works in the background. You find its page in the Start menu.$3$\r$\n$\r$\nRestart now?" /SD IDNO IDNO later
	Reboot
	later:
FunctionEnd
