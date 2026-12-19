@echo off
go build -o osm.exe .
if %errorlevel% neq 0 exit /b %errorlevel%
osm.exe
