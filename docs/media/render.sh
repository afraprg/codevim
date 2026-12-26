#!/usr/bin/env bash
# Renders the README media from the real application:
#
#   docs/images/hero.png   the screenshot at the top of the README
#   docs/images/demo.gif   the screen recording
#   site/demo.mp4          the same recording for the website, with
#   site/demo-poster.jpg   the picture shown before it plays
#
# TestReadmeMedia (internal/app/media_test.go) drives codevim with a script
# on a simulated screen and writes every frame as HTML. This script turns the
# frames into images with headless Chrome, and the images into a GIF with
# ffmpeg. Needs: Go, git, zsh, Google Chrome (or Chromium), ffmpeg and
# ImageMagick.
#
#   docs/media/render.sh            # both
#   docs/media/render.sh hero       # only the screenshot
#   docs/media/render.sh video      # only the website's video, from the GIF as it is
set -euo pipefail

cd "$(dirname "$0")/../.."
what=${1:-all}
out=docs/images
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

chrome=${CHROME:-}
if [ -z "$chrome" ]; then
  for c in "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome" \
           "/Applications/Chromium.app/Contents/MacOS/Chromium" \
           google-chrome chromium chromium-browser; do
    if command -v "$c" >/dev/null 2>&1 || [ -x "$c" ]; then chrome=$c; break; fi
  done
fi
[ -n "$chrome" ] || { echo "Chrome not found; set CHROME=/path/to/chrome" >&2; exit 1; }
for tool in ffmpeg magick; do
  command -v $tool >/dev/null || { echo "$tool is required" >&2; exit 1; }
done

if [ "$what" != video ]; then
  echo "recording frames…"
  CODEVIM_MEDIA="$work" go test -count=1 -run 'TestReadmeMedia' ./internal/app >/dev/null
fi

# shot <html> <png> <scale> <query>: one page to a transparent PNG, trimmed
# to the window (and its shadow).
shot() {
  local profile
  profile=$(mktemp -d "$work/profile.XXXX")
  "$chrome" --headless=new --disable-gpu --hide-scrollbars --mute-audio \
    --no-first-run --no-default-browser-check --user-data-dir="$profile" \
    --default-background-color=00000000 --force-device-scale-factor="$3" \
    --window-size=1400,1100 --screenshot="$2" "file://$1$4" >/dev/null 2>&1
  rm -rf "$profile"
  # Drop the faint edge of the shadow so the image is not mostly margin.
  magick "$2" -bordercolor none -border 1 -fuzz 4% -trim +repage "$2"
}
export -f shot
export chrome work

if [ "$what" = all ] || [ "$what" = hero ]; then
  echo "hero.png…"
  shot "$work/hero.html" "$work/hero.png" 2 ""
  magick "$work/hero.png" -strip -define png:compression-level=9 "$out/hero.png"
fi

if [ "$what" = all ] || [ "$what" = demo ]; then
  n=$(wc -l < "$work/demo/frames.txt" | tr -d ' ')
  echo "demo.gif: $n frames…"
  cut -d' ' -f1 "$work/demo/frames.txt" |
    xargs -P 6 -I{} bash -c 'shot "$work/demo/{}.html" "$work/demo/{}.png" 1.25 "?flat"'
  # Every frame the same size (trim can differ by a pixel at the edges).
  size=$(magick identify -format '%wx%h' "$work/demo/0000.png")
  : > "$work/demo/list.txt"
  while read -r name secs; do
    magick "$work/demo/$name.png" -background none -gravity northwest -extent "$size" "$work/demo/$name.png"
    printf "file '%s'\nduration %s\n" "$work/demo/$name.png" "$secs" >> "$work/demo/list.txt"
  done < "$work/demo/frames.txt"
  last=$(tail -1 "$work/demo/frames.txt" | cut -d' ' -f1)
  printf "file '%s'\n" "$work/demo/$last.png" >> "$work/demo/list.txt"
  ffmpeg -loglevel error -y -f concat -safe 0 -i "$work/demo/list.txt" \
    -vf "split[a][b];[a]palettegen=max_colors=256:stats_mode=full:reserve_transparent=1[p];[b][p]paletteuse=dither=none:diff_mode=rectangle:alpha_threshold=128" \
    -fps_mode vfr -loop 0 "$out/demo.gif"
fi

if [ "$what" = all ] || [ "$what" = demo ] || [ "$what" = video ]; then
  echo "site/demo.mp4…"
  # H.264 needs even sizes and no transparency: the window's rounded corners
  # are filled with the page's background.
  flat="color=0x14171d[c];[c][0:v]scale2ref[c][v];[c][v]overlay=shortest=1,crop=trunc(iw/2)*2:trunc(ih/2)*2,setsar=1"
  ffmpeg -loglevel error -y -i "$out/demo.gif" -filter_complex "$flat,format=yuv420p" \
    -c:v libx264 -preset slow -crf 26 -fps_mode vfr -movflags +faststart -an site/demo.mp4
  ffmpeg -loglevel error -y -ss 30 -i site/demo.mp4 -frames:v 1 -q:v 4 site/demo-poster.jpg
fi

ls -lh "$out"/hero.png "$out"/demo.gif site/demo.mp4 site/demo-poster.jpg 2>/dev/null || true
