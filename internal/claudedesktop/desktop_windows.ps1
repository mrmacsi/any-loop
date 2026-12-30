$ErrorActionPreference = 'Stop'
Add-Type -AssemblyName UIAutomationClient, UIAutomationTypes, System.Windows.Forms

function Find-Controls($root, $type, $name) {
    $byType = [Windows.Automation.PropertyCondition]::new(
        [Windows.Automation.AutomationElement]::ControlTypeProperty, $type)
    if ($name) {
        $byName = [Windows.Automation.PropertyCondition]::new(
            [Windows.Automation.AutomationElement]::NameProperty, $name)
        $byType = [Windows.Automation.AndCondition]::new($byType, $byName)
    }
    foreach ($item in $root.FindAll([Windows.Automation.TreeScope]::Descendants, $byType)) {
        $item
    }
}

function Get-Draft($field) {
    $pattern = $null
    if ($field.TryGetCurrentPattern([Windows.Automation.ValuePattern]::Pattern, [ref]$pattern)) {
        return $pattern.Current.Value
    }
    if ($field.TryGetCurrentPattern([Windows.Automation.TextPattern]::Pattern, [ref]$pattern)) {
        return $pattern.DocumentRange.GetText(-1)
    }
    return $null
}

function Test-EmptyDraft($draft) {
    return $null -ne $draft -and $draft.Trim([char[]]"`r`n").Length -eq 0
}

function Find-Send($page) {
    Find-Controls $page ([Windows.Automation.ControlType]::Button) 'Send' |
        Where-Object { $_.Current.IsEnabled -and !$_.Current.IsOffscreen }
}

try {
    $prompt = [Text.Encoding]::UTF8.GetString([Convert]::FromBase64String([Console]::In.ReadToEnd()))
    $apps = @(Get-Process -Name Claude -ErrorAction SilentlyContinue | Where-Object { $_.MainWindowHandle -ne 0 })
    if ($apps.Count -ne 1) { 'window'; exit }
    $window = [Windows.Automation.AutomationElement]::FromHandle($apps[0].MainWindowHandle)
    for ($check = 0; $check -lt 5; $check++) {
        $pages = @(Find-Controls $window ([Windows.Automation.ControlType]::Document) |
            Where-Object { $_.Current.Name -clike '*Claude Code' })
        if ($pages.Count -gt 0) { break }
        Start-Sleep -Milliseconds 100
    }
    if ($pages.Count -ne 1) { 'code'; exit }
    $session = $pages[0].Current.Name
    $fields = @(Find-Controls $pages[0] ([Windows.Automation.ControlType]::Edit) 'Prompt')
    if ($fields.Count -ne 1) { 'field'; exit }
    $field = $fields[0]
    if (!(Test-EmptyDraft (Get-Draft $field)) -or @(Find-Send $pages[0]).Count -gt 0) { 'draft'; exit }

    # Pasting into the contenteditable dispatches the same edit events as user input.
    Add-Type -Namespace Tether -Name Desktop -MemberDefinition @'
        [DllImport("user32.dll")] public static extern IntPtr GetForegroundWindow();
        [DllImport("user32.dll")] public static extern uint GetClipboardSequenceNumber();
'@
    $field.SetFocus()
    if ([Tether.Desktop]::GetForegroundWindow() -ne $apps[0].MainWindowHandle -or !$field.Current.HasKeyboardFocus) {
        'focus'; exit
    }
    $clipboard = [Windows.Forms.Clipboard]::GetDataObject()
    [Windows.Forms.Clipboard]::SetText($prompt)
    $sequence = [Tether.Desktop]::GetClipboardSequenceNumber()
    try {
        if ($pages[0].Current.Name -cne $session) { 'changed'; exit }
        if ([Tether.Desktop]::GetForegroundWindow() -ne $apps[0].MainWindowHandle -or !$field.Current.HasKeyboardFocus) {
            'focus'; exit
        }
        if (!(Test-EmptyDraft (Get-Draft $field))) { 'draft'; exit }
        [Windows.Forms.SendKeys]::SendWait('^v')
        for ($check = 0; $check -lt 15 -and (Test-EmptyDraft (Get-Draft $field)); $check++) {
            Start-Sleep -Milliseconds 100
        }
    } finally {
        if ([Tether.Desktop]::GetClipboardSequenceNumber() -eq $sequence) {
            if ($null -eq $clipboard) { [Windows.Forms.Clipboard]::Clear() }
            else { [Windows.Forms.Clipboard]::SetDataObject($clipboard, $true) }
        }
    }

    for ($attempt = 0; $attempt -lt 20; $attempt++) {
        $buttons = @(Find-Send $pages[0])
        if ($buttons.Count -eq 1) {
            if ($pages[0].Current.Name -cne $session) { 'changed'; exit }
            $draft = Get-Draft $field
            if ($null -eq $draft -or $draft.Replace("`r`n", "`n").TrimEnd("`n") -cne $prompt.TrimEnd("`n")) {
                'mismatch'; exit
            }
            $pattern = $null
            if (!$buttons[0].TryGetCurrentPattern([Windows.Automation.InvokePattern]::Pattern, [ref]$pattern)) {
                'button'; exit
            }
            $pattern.Invoke()
            for ($check = 0; $check -lt 10; $check++) {
                if (Test-EmptyDraft (Get-Draft $field)) { 'sent'; exit }
                Start-Sleep -Milliseconds 100
            }
            'unconfirmed'; exit
        }
        Start-Sleep -Milliseconds 100
    }
    'button'
} catch {
    'automation'
}
