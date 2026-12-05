# Osmium's interactive fish, for every user: no greeting, the Starship
# prompt, zoxide's z and fzf's key bindings (Ctrl+R, Ctrl+T, Alt+C), each
# only when its program is installed. fish reads vendor_conf.d before
# ~/.config/fish/config.fish, so a user's own config can change any of it.
status is-interactive; or return

set -g fish_greeting

# The Linux text console has no font with the prompt's powerline glyphs.
if command -q starship; and test "$TERM" != linux
    starship init fish | source
end
if command -q zoxide
    zoxide init fish | source
end
if command -q fzf
    fzf --fish | source
end
