@echo off
setlocal
where cl.exe >nul 2>nul
if %errorlevel% equ 0 goto :build

set "VSWHERE=%ProgramFiles(x86)%\Microsoft Visual Studio\Installer\vswhere.exe"
if exist "%VSWHERE%" (
    for /f "usebackq tokens=*" %%i in (`"%VSWHERE%" -latest -products * -requires Microsoft.VisualStudio.Component.VC.Tools.x86.x64 -property installationPath`) do (
        if exist "%%i\VC\Auxiliary\Build\vcvars32.bat" (
            call "%%i\VC\Auxiliary\Build\vcvars32.bat" >nul
            goto :build
        )
    )
)

echo [ERROR] MSVC x86 toolchain ^(vcvars32.bat^) not found. Run from x86 Native Tools Command Prompt.
exit /b 1

:build
cd /d "%~dp0plugins\DpsMeter"
rc /nologo /fo DpsMeter.res DpsMeter.rc
if errorlevel 1 exit /b 1
cl /nologo /DUNICODE /D_UNICODE /std:c++17 /utf-8 /O2 /MT /EHsc /Brepro /LD DpsMeter.cpp DpsMeter.res /link /Brepro /OUT:DpsMeter.dll user32.lib gdi32.lib gdiplus.lib ole32.lib
if errorlevel 1 exit /b 1

cd /d "%~dp0plugins\CombatPower"
rc /nologo /fo CombatPower.res CombatPower.rc
if errorlevel 1 exit /b 1
cl /nologo /DUNICODE /D_UNICODE /std:c++17 /utf-8 /O2 /MT /EHsc /Brepro /LD CombatPower.cpp CombatPowerFormula.cpp CombatPower.res /link /Brepro /OUT:CombatPower.dll user32.lib gdi32.lib
if errorlevel 1 exit /b 1

cd /d "%~dp0plugins\BotPartyAI"
cl /nologo /W3 /DUNICODE /D_UNICODE /std:c++17 /utf-8 /O2 /MT /EHa /Brepro /LD BotPartyAI.cpp /link /Brepro /OUT:BotPartyAI.dll /SUBSYSTEM:WINDOWS,5.01 user32.lib kernel32.lib
exit /b %errorlevel%
