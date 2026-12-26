# The demo video, recorded by a script: make demo-video
# https://github.com/charmbracelet/vhs. Waiting times are cut, never the numbers on screen.
Output docs/images/demo.gif
Output bin/neuroops-demo.mp4

Require kubectl

Set Shell bash
Set Width 1600
Set Height 1080
Set FontSize 22
Set FontFamily "Menlo"
Set Padding 24
Set Margin 30
Set MarginFill "#0b3a6f"
Set BorderRadius 14
Set WindowBar Colorful
Set Framerate 24
Set TypingSpeed 55ms
Set CursorBlink false
Set Theme { "name": "NeuroOps", "black": "#1b2636", "red": "#ff6b6b", "green": "#2fd38a", "yellow": "#ffd43b", "blue": "#4dabf7", "magenta": "#b197fc", "cyan": "#22d3ee", "white": "#d6deeb", "brightBlack": "#5c6b80", "brightRed": "#ff8787", "brightGreen": "#51e3a4", "brightYellow": "#ffe066", "brightBlue": "#74c0fc", "brightMagenta": "#d0bfff", "brightCyan": "#67e8f9", "brightWhite": "#ffffff", "background": "#0d1520", "foreground": "#d6deeb", "selection": "#24476b", "cursor": "#4dabf7" }

Hide
Type "clear"
Enter
Sleep 400ms
Show

# 1. The logo, and every command.
Type "kubectl neuroops"
Sleep 300ms
Enter
Sleep 4500ms

# 2. Is everything ready?
Hide
Type "clear"
Enter
Sleep 400ms
Show
Type "kubectl neuroops doctor"
Sleep 300ms
Enter
Wait+Screen@60s /AI advisor/
Sleep 3s

# 3. Break an app, find the cause, fix it.
Hide
Type "clear"
Enter
Sleep 400ms
Show
Type "kubectl neuroops demo --keep --pause 7s"
Sleep 300ms
Enter
Wait+Screen@3m /A bad change is deployed/
Sleep 4s
Hide
Wait+Screen@5m /NeuroOps answered/
Show
Wait+Screen@3m /(Recovered in|no fix proposed)/
Sleep 8s

# 4. The same incident in the live view.
Hide
Type "clear"
Enter
Sleep 400ms
Show
Type "kubectl neuroops tui"
Sleep 300ms
Enter
Wait+Screen@60s /AI diagnosis/
Sleep 8s
Tab
Sleep 4s
Tab
Sleep 4s
Type "q"
Sleep 1s
