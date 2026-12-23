#!/bin/bash
# loadbars-remote.sh - Emits loadbars protocol (M LOADAVG, M MEMSTATS, M NETSTATS, M DISKSTATS, M CPUSTATS)
# for local or remote execution. No Perl required.
# Usage: bash loadbars-remote.sh
#
# This runs all the time on every monitored host, so it uses bash builtins only
# (no cat, tail or sleep processes) and sends only what loadbars displays. Each
# section is printed at once and ends with "M END", so the client never sees a
# half-updated sample. A failing printf means that the client is gone.

# Interval for CPU sampling (seconds)
INTERVAL=0.14

LC_ALL=C # byte-wise string handling, much faster than UTF-8
set -f   # the unquoted expansions below must split into words, not glob
NL=$'\n'
SPACES=$' \t\n'

# "read -t" on a pipe that never has data is a sleep without starting a process.
# Fall back to sleep where that does not time out properly (e.g. bash 3).
nap() { sleep "$INTERVAL" 2>/dev/null || sleep 1; }
if (exec 9<> <(:)) 2>/dev/null && exec 9<> <(:); then
  read -r -t 0.01 -u 9 _ 2>/dev/null
  [ $? -gt 128 ] && nap() { read -r -t "$INTERVAL" -u 9 _; }
fi

while true; do
  # Load average: first 3 fields of /proc/loadavg joined by ;
  l1= l5= l15=
  read -r l1 l5 l15 _ 2>/dev/null < /proc/loadavg
  out="M LOADAVG$NL${l1:-0};${l5:-0};${l15:-0}$NL"

  # Memory: only the /proc/meminfo keys that are displayed
  out+="M MEMSTATS$NL"
  buf=
  read -r -d '' buf 2>/dev/null < /proc/meminfo
  IFS=$NL
  for line in $buf; do
    case $line in
      MemTotal:* | MemFree:* | SwapTotal:* | SwapFree:*) out+="$line$NL" ;;
    esac
  done

  # Network: /proc/net/dev, "iface: rx... tx..." after 2 header lines (which contain a |)
  out+="M NETSTATS$NL"
  buf=
  read -r -d '' buf 2>/dev/null < /proc/net/dev
  IFS=$NL
  for line in $buf; do
    case $line in *'|'*) continue ;; esac
    IFS=$SPACES
    set -- ${line/:/ }
    # $1=iface, $2=rx_bytes $3=rx_packets $4=rx_errs $5=rx_drop ... $10=tx_bytes $11=tx_packets $12=tx_errs $13=tx_drop
    [ -n "$2" ] && out+="$1:b=${2:-0};tb=${10:-0};p=${3:-0};tp=${11:-0} e=${4:-0};te=${12:-0};d=${5:-0};td=${13:-0}$NL"
  done

  # Disk: /proc/diskstats, one line per block device with cumulative counters.
  # Devices that are never displayed (see isWholeDisk) are left out.
  out+="M DISKSTATS$NL"
  buf=
  read -r -d '' buf 2>/dev/null < /proc/diskstats
  IFS=$NL
  for line in $buf; do
    IFS=$SPACES
    set -- $line
    # $1=major $2=minor $3=device $4=reads_completed $5=reads_merged
    # $6=sectors_read $7=ms_reading $8=writes_completed $9=writes_merged
    # $10=sectors_written $11=ms_writing $12=ios_in_progress $13=ms_io
    case $3 in '' | loop* | ram* | zram* | dm-* | md*) continue ;; esac
    out+="$3:rs=${6:-0};ws=${10:-0};rt=${7:-0};wt=${11:-0};io=${13:-0}$NL"
  done
  IFS=$SPACES
  printf '%sM END\n' "$out" || exit 0

  # CPU: the cpu lines of /proc/stat, 20 times with INTERVAL sleep. They come first
  # in the file; reading stops at the first "i", which is the start of the "intr"
  # line (often many KB long). The lines are joined with ; because bash writes
  # output line by line.
  for _ in 1 2 3 4 5 6 7 8 9 10 11 12 13 14 15 16 17 18 19 20; do
    buf=
    read -r -d i buf 2>/dev/null < /proc/stat
    printf 'M CPUSTATS\n%s\nM END\n' "${buf//$NL/;}" || exit 0
    nap
  done
done
