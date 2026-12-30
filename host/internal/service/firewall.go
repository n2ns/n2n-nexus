package service

import (
	"fmt"
	"strings"
)

// WindowsRemoveFirewallScript removes the inbound rules that
// WindowsFirewallScript adds. Without such rules it exits 0 and asks for
// nothing; otherwise it deletes them through a UAC prompt and exits 0 once
// both are gone, 1 when the prompt was declined or netsh failed.
func WindowsRemoveFirewallScript(port, discoveryPort int) string {
	tcp, udp := FirewallRuleNames(port, discoveryPort)
	const exists = `function Test-Rule { foreach ($name in $rules) { netsh advfirewall firewall show rule name="$name" | Out-Null; if ($LASTEXITCODE -eq 0) { return $true } }; return $false }
`
	rules := fmt.Sprintf("$rules = %s, %s\n", psQuote(tcp), psQuote(udp)) + exists
	inner := rules + `foreach ($name in $rules) { netsh advfirewall firewall delete rule name="$name" | Out-Null }
if (Test-Rule) { exit 1 }
exit 0
`
	quoted := PowerShellArgs(inner)
	for i, a := range quoted {
		quoted[i] = psQuote(a)
	}
	return psPreamble + rules + fmt.Sprintf(`if (-not (Test-Rule)) { exit 0 }
$p = Start-Process -FilePath powershell.exe -Verb RunAs -Wait -PassThru -WindowStyle Hidden -ArgumentList %s
exit $p.ExitCode
`, strings.Join(quoted, ","))
}
