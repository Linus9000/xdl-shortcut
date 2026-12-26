#!/bin/sh
# Run on a Mac: signs the shortcut and opens it for import.
set -e
cd "$(dirname "$0")"
shortcuts sign --mode anyone --input XDL.unsigned.shortcut --output XDL.shortcut
open XDL.shortcut
