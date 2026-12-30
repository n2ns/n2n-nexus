param([string]$Text,[string]$Out,[string]$Play)
Add-Type -AssemblyName System.Speech
if ($Play) { (New-Object System.Media.SoundPlayer $Play).PlaySync(); exit }
$s = New-Object System.Speech.Synthesis.SpeechSynthesizer
$v = $s.GetInstalledVoices() | Where-Object { $_.VoiceInfo.Culture.Name -eq 'zh-CN' } | Select-Object -First 1
if (-not $v) { 'no Chinese voice'; exit 1 }
$s.SelectVoice($v.VoiceInfo.Name); $v.VoiceInfo.Name
if ($Out) { $s.SetOutputToWaveFile($Out); $s.Speak([Text.Encoding]::UTF8.GetString([Convert]::FromBase64String($Text))); $s.Dispose() }
