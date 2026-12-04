# Osmium live ISO: start the installer on the first console.
[[ -f ~/.bashrc ]] && . ~/.bashrc

if [[ $(tty) == /dev/tty1 && ! -e /run/credentials/@system/osmium.answers ]]; then
    osmium-console
    echo
    echo "The Osmium installer exited. Run 'osmium-install' to start it again."
fi
