# make.ps1 rebuilds Kinoria's test patterns (internal/patterns/files) from scratch.
#
# Everything is synthetic: pictures drawn by ffmpeg, voice spoken by the local Windows speech synthesizer
# (System.Speech, French voice). The committed files are the reference; this script is only needed to remake them.
#
# Requirements (Windows PowerShell 5.1, development PC):
#   - ffmpeg and ffprobe on PATH, with libx265 (10 bits), libx264, eac3/ac3 and the experimental truehd encoder;
#   - dovi_tool (Dolby Vision RPU tooling): $env:DOVI_TOOL, or dovi_tool on PATH;
#   - an installed French voice (fr-FR) for System.Speech.
#
# Usage: powershell -NoProfile -ExecutionPolicy Bypass -File internal/patterns/make.ps1
#
# The file is saved as UTF-8 with a BOM: Windows PowerShell 5.1 reads a script without one in the ANSI code page
# and would garble the accented texts drawn on screen and spoken by the voice.

param([switch]$SoundOnly) # -SoundOnly rebuilds only the three sound patterns

$ErrorActionPreference = 'Stop'
Set-StrictMode -Version 3

$here = Split-Path -Parent $MyInvocation.MyCommand.Path
$out = Join-Path $here 'files'
$font = Join-Path $here '..\..\tv\app\src\main\assets\fonts\Archivo-CondensedExtraBold.ttf'
$dovi = if ($env:DOVI_TOOL) { $env:DOVI_TOOL } else { 'dovi_tool' }

# Intermediate files (voices, raw HEVC, RPU) live in a temporary folder, removed at the end (kept on failure).
$work = Join-Path ([IO.Path]::GetTempPath()) ('kinoria-patterns-' + [Guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Path $work | Out-Null
New-Item -ItemType Directory -Force -Path $out | Out-Null
# Filters refer to the font and the texts by relative names (no drive colon to escape in filter graphs).
Copy-Item $font (Join-Path $work 'font.ttf')
$utf8 = New-Object System.Text.UTF8Encoding($false)

# Colours of the "Avant-première" style: neutral black, vermilion, light grey.
$black = '0x0B0B0B'
$vermilion = '0xE8432E'
$grey = '0x2A2A2A'
$light = '0xEDEDED'
# SDR pictures are tagged BT.709 (the encoder flags alone do not reach the stream from a filter graph).
$sdr = 'setparams=range=tv:color_primaries=bt709:color_trc=bt709:colorspace=bt709'

function Invoke-Tool([string]$exe, [string[]]$arguments) {
	Push-Location $work
	try {
		& $exe @arguments
		if ($LASTEXITCODE -ne 0) { throw "$exe failed (exit $LASTEXITCODE): $($arguments -join ' ')" }
	} finally { Pop-Location }
}

function Invoke-FFmpeg([string[]]$arguments) {
	Invoke-Tool 'ffmpeg' (@('-hide_banner', '-loglevel', 'error', '-nostats', '-y') + $arguments)
}

# Write-Text stores a text for drawtext (textfile=), UTF-8 without BOM; returns its file name.
$script:texts = 0
function Write-Text([string]$text) {
	$script:texts++
	$name = "text$($script:texts).txt"
	[IO.File]::WriteAllText((Join-Path $work $name), $text, $utf8)
	return $name
}

# Get-DrawText returns a drawtext filter for a text, centred horizontally unless x is given.
function Get-DrawText([string]$text, [int]$size, [string]$y, [string]$color = $light, [string]$x = '(w-text_w)/2', [string]$enable = '') {
	$f = "drawtext=fontfile=font.ttf:textfile=$(Write-Text $text):fontsize=$($size):fontcolor=$($color):x='$($x)':y=$($y)"
	if ($enable) { $f += ":enable='$enable'" }
	return $f
}

function Get-Probe([string]$file) {
	$json = & ffprobe -v error -show_streams -show_format -of json $file
	if ($LASTEXITCODE -ne 0) { throw "ffprobe failed on $file" }
	return ($json -join "`n") | ConvertFrom-Json
}

function Assert-That([bool]$ok, [string]$what) {
	if (-not $ok) { throw "check failed: $what" }
}

# ---------------------------------------------------------------------------------------------------------------
# Sound: a silent lead-in of 4 s (a receiver needs a moment to lock onto the Dolby bitstream), then six segments of
# 4 s, one per 5.1 channel, each on its own channel only. Each voice is spoken twice in its segment.
# ---------------------------------------------------------------------------------------------------------------

Add-Type -AssemblyName System.Speech
$synth = New-Object System.Speech.Synthesis.SpeechSynthesizer
$voice = $synth.GetInstalledVoices() | Where-Object { $_.Enabled -and $_.VoiceInfo.Culture.Name -eq 'fr-FR' } | Select-Object -First 1
if (-not $voice) { throw 'no French (fr-FR) voice installed for System.Speech' }
$synth.SelectVoice($voice.VoiceInfo.Name)
$synth.Rate = -1
$wavFormat = New-Object System.Speech.AudioFormat.SpeechAudioFormatInfo(48000, [System.Speech.AudioFormat.AudioBitsPerSample]::Sixteen, [System.Speech.AudioFormat.AudioChannel]::Mono)

# Announcement order, then for each channel: ffmpeg channel name, French and English names, short label and the
# position of its box in the speaker diagram (x, y on a 1920x1080 picture).
$lead = 4
$segment = 4
$channels = @(
	@{ Ch = 'FL'; Fr = 'Avant gauche'; En = 'Front left'; Say = 'Avant gauche'; Label = 'FL'; X = 560; Y = 600 },
	@{ Ch = 'FC'; Fr = 'Centre'; En = 'Centre'; Say = 'Centre'; Label = 'C'; X = 890; Y = 560 },
	@{ Ch = 'FR'; Fr = 'Avant droit'; En = 'Front right'; Say = 'Avant droit'; Label = 'FR'; X = 1220; Y = 600 },
	@{ Ch = 'SR'; Fr = 'Arrière droit'; En = 'Surround right'; Say = 'Arrière droit'; Label = 'SR'; X = 1320; Y = 860 },
	@{ Ch = 'SL'; Fr = 'Arrière gauche'; En = 'Surround left'; Say = 'Arrière gauche'; Label = 'SL'; X = 460; Y = 860 },
	@{ Ch = 'LFE'; Fr = 'Caisson de basses'; En = 'Subwoofer (LFE)'; Say = 'Caisson de basses'; Label = 'LFE'; X = 890; Y = 860 }
)
$total = $lead + $segment * $channels.Count

for ($i = 0; $i -lt $channels.Count; $i++) {
	$synth.SetOutputToWaveFile((Join-Path $work "voice$i.wav"), $wavFormat)
	$synth.Speak($channels[$i].Say)
}
$synth.SetOutputToNull()
$synth.Dispose()

# Audio: each voice delayed to its segment and padded to the full length, then joined as one channel of the 5.1
# layout. The subwoofer also gets a 50 Hz tone, since receivers low-pass that channel and the voice alone is faint.
$graph = @()
for ($i = 0; $i -lt $channels.Count; $i++) {
	$start = $lead + $i * $segment
	$d1 = [int](($start + 0.3) * 1000); $d2 = [int](($start + 2.3) * 1000)
	$graph += "[$($i):a]aresample=48000,aformat=channel_layouts=mono,asplit=2[s$($i)a][s$($i)b]"
	$graph += "[s$($i)a]adelay=$($d1):all=1,apad=whole_dur=$total[d$($i)a]"
	$graph += "[s$($i)b]adelay=$($d2):all=1,apad=whole_dur=$total[d$($i)b]"
	$chain = "[d$($i)a][d$($i)b]amix=inputs=2:normalize=0:duration=first,atrim=end=$total"
	if ($channels[$i].Ch -eq 'LFE') {
		# The tone is generated over the whole length, faded in and out around the segment (no clicks).
		$from = $start; $to = $from + $segment - 0.5
		$graph += "$chain,volume=0.6[v$i]"
		$graph += "aevalsrc='0.5*sin(2*PI*50*t)*max(0,min(1,min((t-$from)/0.1,($to-t)/0.2)))':s=48000:d=$($total):c=mono[t$i]"
		$graph += "[v$i][t$i]amix=inputs=2:normalize=0:duration=first[c$i]"
	} else {
		$graph += "$chain[c$i]"
	}
}
$map = (0..($channels.Count - 1) | ForEach-Object { "$_.0-$($channels[$_].Ch)" }) -join '|'
$graph += (0..($channels.Count - 1) | ForEach-Object { "[c$_]" }) -join ''
$graph[-1] += "join=inputs=$($channels.Count):channel_layout=5.1(side):map=$map[a]"
[IO.File]::WriteAllText((Join-Path $work 'sound-audio.txt'), ($graph -join ";`n"), $utf8)
$voices = 0..($channels.Count - 1) | ForEach-Object { '-i', "voice$_.wav" }
Invoke-FFmpeg ($voices + @('-/filter_complex', 'sound-audio.txt', '-map', '[a]', '-c:a', 'pcm_s24le', 'sound.wav'))

# Picture of the sound patterns: the speaker diagram, the active speaker in vermilion, its name in French and English.
function New-SoundVideo([string]$name, [string]$title) {
	$f = @("color=c=$($black):s=1920x1080:r=25:d=$total")
	$f += Get-DrawText 'KINORIA · TEST 5.1' 40 '90' $vermilion
	$f += Get-DrawText $title 64 '150'
	foreach ($c in $channels) {
		$f += "drawbox=x=$($c.X):y=$($c.Y):w=140:h=110:color=$($grey):t=fill"
	}
	for ($i = 0; $i -lt $channels.Count; $i++) {
		$c = $channels[$i]
		$on = "between(t,$($lead + $i * $segment),$($lead + ($i + 1) * $segment - 0.001))"
		$f += "drawbox=x=$($c.X):y=$($c.Y):w=140:h=110:color=$($vermilion):t=fill:enable='$on'"
		$f += Get-DrawText $c.Fr 110 '300' $light '(w-text_w)/2' $on
		$f += Get-DrawText $c.En 64 '430' '0x9A9A9A' '(w-text_w)/2' $on
	}
	foreach ($c in $channels) {
		$f += Get-DrawText $c.Label 44 "$($c.Y + 32)" $light "$($c.X)+(140-text_w)/2"
	}
	$intro = "lt(t,$lead)"
	$f += Get-DrawText 'Le test commence…' 110 '300' $light '(w-text_w)/2' $intro
	$f += Get-DrawText 'Starting…' 64 '430' '0x9A9A9A' '(w-text_w)/2' $intro
	$f += Get-DrawText 'Chaque haut-parleur doit parler seul, à sa place · Each speaker should speak alone, in its place' 34 '1010' '0x9A9A9A'
	$f += $sdr
	[IO.File]::WriteAllText((Join-Path $work "$name-video.txt"), ($f -join ",`n"), $utf8)
	Invoke-FFmpeg @('-/filter_complex', "$name-video.txt", '-c:v', 'libx264', '-preset', 'slow', '-tune', 'stillimage',
		'-crf', '26', '-pix_fmt', 'yuv420p', '-g', '75', '-color_primaries', 'bt709', '-color_trc', 'bt709',
		'-colorspace', 'bt709', "$name-video.mp4")
}

$sounds = @(
	@{ ID = 'sound-eac3'; Title = 'Dolby Digital Plus (E-AC3) 5.1'; Codec = 'eac3'; Args = @('-c:a', 'eac3', '-b:a', '640k') },
	@{ ID = 'sound-ac3'; Title = 'Dolby Digital (AC3) 5.1'; Codec = 'ac3'; Args = @('-c:a', 'ac3', '-b:a', '640k') },
	@{ ID = 'sound-truehd'; Title = 'Dolby TrueHD 5.1'; Codec = 'truehd'; Args = @('-c:a', 'truehd', '-strict', '-2', '-sample_fmt', 's32p') }
)
foreach ($s in $sounds) {
	New-SoundVideo $s.ID $s.Title
	$file = Join-Path $out "$($s.ID).mkv"
	Invoke-FFmpeg (@('-i', "$($s.ID)-video.mp4", '-i', 'sound.wav', '-map', '0:v', '-map', '1:a', '-c:v', 'copy') + $s.Args +
		@('-metadata:s:a:0', 'language=fre', '-metadata:s:a:0', "title=$($s.Title)", '-map_metadata', '-1',
			'-fflags', '+bitexact', '-shortest', $file))
	$p = Get-Probe $file
	$a = @($p.streams | Where-Object { $_.codec_type -eq 'audio' })
	$v = @($p.streams | Where-Object { $_.codec_type -eq 'video' })
	Assert-That ($a.Count -eq 1 -and $a[0].codec_name -eq $s.Codec) "$($s.ID): audio codec $($s.Codec)"
	Assert-That ($a[0].channels -eq 6 -and $a[0].channel_layout -like '5.1*') "$($s.ID): 5.1 channel layout"
	Assert-That ($v.Count -eq 1 -and $v[0].codec_name -eq 'h264' -and $v[0].width -eq 1920) "$($s.ID): 1080p H.264 video"
	Assert-That ([double]$p.format.duration -ge $total - 0.1) "$($s.ID): $total s long (got $($p.format.duration))"
	Assert-That ($v[0].color_primaries -eq 'bt709') "$($s.ID): BT.709 picture"
	Write-Host "ok $file"
}

if ($SoundOnly) {
	Remove-Item -Recurse -Force $work
	return
}

# ---------------------------------------------------------------------------------------------------------------
# Picture: HDR10 (PQ, mastering 1000 nits) and Dolby Vision profile 8.1 on the same picture.
# ---------------------------------------------------------------------------------------------------------------

# PQ (SMPTE ST 2084) code value, 10 bits limited range, for a luminance in nits.
function Get-PQ10([double]$nits) {
	$m1 = 0.1593017578125; $m2 = 78.84375; $c1 = 0.8359375; $c2 = 18.8515625; $c3 = 18.6875
	$y = [Math]::Pow($nits / 10000, $m1)
	$e = [Math]::Pow(($c1 + $c2 * $y) / (1 + $c3 * $y), $m2)
	return [int][Math]::Round(64 + 876 * $e)
}

# The picture is drawn once (geq on a single frame, 10-bit luma written directly as PQ codes), then repeated.
# Top: continuous ramp from 0 to 1000 nits (linear in PQ code) with graduated marks. Bottom: ten patches from
# 100 to 1000 nits. Texts are at about 200 nits (diffuse white), so they do not dazzle.
$W = 3840; $H = 2160; $fps = 24; $seconds = 10
$black10 = 64; $top10 = Get-PQ10 1000
$ramp = "$black10+($top10-$black10)*X/W"
$patchW = 384
$steps = 1..10 | ForEach-Object { Get-PQ10 ($_ * 100) }
$patch = "$black10"
for ($i = 9; $i -ge 0; $i--) { $patch = "if(lt(X,$(($i + 1) * $patchW)),$($steps[$i]),$patch)" }
$patch = "if(lt(mod(X,$patchW),24)+gt(mod(X,$patchW),$($patchW - 24)),$black10,$patch)"
$lum = "if(between(Y,520,1039),$ramp,if(between(Y,1300,1739),$patch,$black10))"
$text = '0x949494' # about 200 nits once read as PQ
$f = @("color=c=black:s=$($W)x$($H):r=$($fps):d=$seconds", 'trim=end_frame=1', 'format=yuv444p10le',
	"geq=lum='$lum':cb=512:cr=512")
$f += Get-DrawText 'KINORIA · HDR10 · PQ · 1000 NITS' 120 '130' $text
$f += Get-DrawText 'Le dégradé doit monter sans palier jusqu''à 1000 · The ramp should rise smoothly up to 1000' 64 '320' $text
foreach ($n in 0, 1, 10, 100, 200, 400, 1000) {
	$x = [int](($W - 8) * ((Get-PQ10 $n) - $black10) / ($top10 - $black10))
	$f += "drawbox=x=$($x):y=1040:w=8:h=60:color=$($text):t=fill"
	$f += Get-DrawText "$n" 56 '1120' $text "max(0,min(w-text_w,$x+4-text_w/2))"
}
for ($i = 0; $i -lt 10; $i++) {
	$f += Get-DrawText "$(($i + 1) * 100)" 56 '1770' $text "$($i * $patchW)+($patchW-text_w)/2"
}
$f += Get-DrawText 'Chaque case doit être plus claire que la précédente · Each patch should be brighter than the previous one' 64 '1900' $text
$f += 'format=yuv420p10le', "loop=loop=$($fps * $seconds - 1):size=1", "setpts=N/($fps*TB)"
[IO.File]::WriteAllText((Join-Path $work 'hdr-video.txt'), ($f -join ",`n"), $utf8)

$x265 = 'colorprim=bt2020:transfer=smpte2084:colormatrix=bt2020nc:range=limited:hdr10=1:hdr10-opt=1:repeat-headers=1' +
	':master-display=G(13250,34500)B(7500,3000)R(34000,16000)WP(15635,16450)L(10000000,1)' +
	':max-cll=1000,400:keyint=48:min-keyint=24:aud=1:info=0'
$hevc = @('-c:v', 'libx265', '-preset', 'slow', '-crf', '20', '-profile:v', 'main10', '-pix_fmt', 'yuv420p10le',
	'-x265-params', $x265, '-color_primaries', 'bt2020', '-color_trc', 'smpte2084', '-colorspace', 'bt2020nc',
	'-color_range', 'tv')
Invoke-FFmpeg (@('-/filter_complex', 'hdr-video.txt') + $hevc + @('-f', 'hevc', 'hdr.hevc'))

function Assert-HDR($p, [string]$id) {
	$v = @($p.streams | Where-Object { $_.codec_type -eq 'video' })
	Assert-That ($v.Count -eq 1 -and $v[0].codec_name -eq 'hevc' -and $v[0].profile -eq 'Main 10') "$($id): HEVC Main 10"
	Assert-That ($v[0].width -eq $W -and $v[0].height -eq $H) "$($id): 3840x2160"
	Assert-That ($v[0].color_transfer -eq 'smpte2084' -and $v[0].color_primaries -eq 'bt2020') "$($id): PQ BT.2020"
	return $v[0]
}

$file = Join-Path $out 'picture-hdr10.mp4'
Invoke-FFmpeg @('-r', "$fps", '-i', 'hdr.hevc', '-c:v', 'copy', '-tag:v', 'hvc1', '-map_metadata', '-1',
	'-fflags', '+bitexact', '-movflags', '+faststart', $file)
$null = Assert-HDR (Get-Probe $file) 'picture-hdr10'
Write-Host "ok $file"

# Dolby Vision 8.1: an RPU generated for the same picture (static metadata matching HDR10), injected into the
# HEVC bitstream, then muxed to MP4 with the Dolby Vision configuration box.
$pqMax = [int][Math]::Round(4095 * ((Get-PQ10 1000) - 64) / 876)
$pqAvg = [int][Math]::Round(4095 * ((Get-PQ10 100) - 64) / 876)
$rpu = @{
	cm_version              = 'V40'
	length                  = $fps * $seconds
	source_min_pq           = 0
	source_max_pq           = $pqMax
	level6                  = @{ max_display_mastering_luminance = 1000; min_display_mastering_luminance = 1;
		max_content_light_level = 1000; max_frame_average_light_level = 400 }
	default_metadata_blocks = @(@{ Level1 = @{ min_pq = 0; max_pq = $pqMax; avg_pq = $pqAvg } })
}
[IO.File]::WriteAllText((Join-Path $work 'rpu.json'), ($rpu | ConvertTo-Json -Depth 5), $utf8)
Invoke-Tool $dovi @('generate', '-p', '8.1', '-j', 'rpu.json', '-o', 'rpu.bin')
Invoke-Tool $dovi @('inject-rpu', '-i', 'hdr.hevc', '--rpu-in', 'rpu.bin', '-o', 'dv.hevc')

# The dovi_rpu bitstream filter reads the RPUs and gives the muxer the Dolby Vision configuration (dvcC box);
# uncompressed metadata, which every Dolby Vision TV reads.
$file = Join-Path $out 'picture-dv.mp4'
Invoke-FFmpeg @('-r', "$fps", '-i', 'dv.hevc', '-c:v', 'copy', '-bsf:v', 'dovi_rpu=compression=none', '-tag:v', 'hvc1',
	'-strict', 'unofficial', '-map_metadata', '-1', '-fflags', '+bitexact', '-movflags', '+faststart', $file)
$v = Assert-HDR (Get-Probe $file) 'picture-dv'
$dv = @()
if ($v.PSObject.Properties['side_data_list']) {
	$dv = @($v.side_data_list | Where-Object { $_.side_data_type -eq 'DOVI configuration record' })
}
Assert-That ($dv.Count -eq 1) 'picture-dv: DOVI configuration record'
Assert-That ($dv[0].dv_profile -eq 8 -and $dv[0].dv_bl_signal_compatibility_id -eq 1) 'picture-dv: Dolby Vision profile 8.1'
Assert-That ($dv[0].rpu_present_flag -eq 1 -and $dv[0].el_present_flag -eq 0) 'picture-dv: RPU without enhancement layer'
# The RPUs themselves are still in the MP4 samples, one per frame.
Invoke-FFmpeg @('-i', $file, '-c', 'copy', '-bsf:v', 'hevc_mp4toannexb', '-f', 'hevc', 'dv-check.hevc')
Invoke-Tool $dovi @('extract-rpu', 'dv-check.hevc', '-o', 'dv-check.bin')
$frames = (Invoke-Tool $dovi @('info', '-i', 'dv-check.bin', '-s')) -join "`n"
Assert-That ($frames -match "Frames:\s*$($fps * $seconds)\b") "picture-dv: one RPU per frame ($frames)"
Write-Host "ok $file"

# ---------------------------------------------------------------------------------------------------------------
# Motion: a bar crossing the screen at constant speed, at the four exact frame rates.
# ---------------------------------------------------------------------------------------------------------------

$motions = @(
	@{ ID = 'motion-23976'; Rate = '24000/1001'; Fr = '23,976 images par seconde'; En = '23.976 frames per second' },
	@{ ID = 'motion-25'; Rate = '25'; Fr = '25 images par seconde'; En = '25 frames per second' },
	@{ ID = 'motion-50'; Rate = '50'; Fr = '50 images par seconde'; En = '50 frames per second' },
	@{ ID = 'motion-60'; Rate = '60'; Fr = '60 images par seconde'; En = '60 frames per second' }
)
foreach ($m in $motions) {
	# The bar crosses 1920 + 160 pixels in 2.5 s (832 px/s), whatever the frame rate; a second, thinner bar runs
	# below at half speed. Even motion: the TV follows the frame rate; regular jerks: it does not.
	$f = @("color=c=$($black):s=1920x1080:r=$($m.Rate):d=10[bg]", "color=c=$($vermilion):s=160x260:r=$($m.Rate):d=10[bar]",
		"color=c=$($light):s=60x120:r=$($m.Rate):d=10[thin]",
		"[bg][bar]overlay=x='mod(t*832,2080)-160':y=420:eval=frame[b1]",
		"[b1][thin]overlay=x='mod(t*416,1980)-60':y=760:eval=frame")
	$g = @(Get-DrawText 'KINORIA · FLUIDITÉ · MOTION' 40 '90' $vermilion)
	$g += Get-DrawText $m.Fr 96 '160'
	$g += Get-DrawText $m.En 56 '280' '0x9A9A9A'
	$g += Get-DrawText 'Les barres doivent glisser sans à-coups · The bars should glide without judder' 36 '1000' '0x9A9A9A'
	$g += $sdr
	$graph = ($f -join ";`n") + ",`n" + ($g -join ",`n")
	[IO.File]::WriteAllText((Join-Path $work "$($m.ID).txt"), $graph, $utf8)
	$file = Join-Path $out "$($m.ID).mp4"
	Invoke-FFmpeg @('-/filter_complex', "$($m.ID).txt", '-c:v', 'libx264', '-preset', 'slow', '-crf', '24',
		'-pix_fmt', 'yuv420p', '-profile:v', 'high', '-g', '48', '-color_primaries', 'bt709', '-color_trc', 'bt709',
		'-colorspace', 'bt709', '-map_metadata', '-1', '-fflags', '+bitexact', '-movflags', '+faststart', $file)
	$p = Get-Probe $file
	$v = @($p.streams | Where-Object { $_.codec_type -eq 'video' })
	Assert-That ($v.Count -eq 1 -and $v[0].codec_name -eq 'h264' -and $v[0].width -eq 1920 -and $v[0].height -eq 1080) "$($m.ID): 1080p H.264"
	Assert-That ($v[0].r_frame_rate -eq $(if ($m.Rate -match '/') { $m.Rate } else { "$($m.Rate)/1" })) "$($m.ID): frame rate $($m.Rate)"
	Assert-That ([double]$p.format.duration -ge 9.9 -and $v[0].color_primaries -eq 'bt709') "$($m.ID): 10 s, BT.709"
	Write-Host "ok $file"
}

Remove-Item -Recurse -Force $work
$size = (Get-ChildItem $out -File | Measure-Object -Property Length -Sum).Sum
Write-Host ('total {0:N1} MB' -f ($size / 1MB))
