package plan

// SnapperConfigName is the snapper config for the root (@) subvolume.
const SnapperConfigName = "root"

// SnapperTemplate is osmium-base's snapper config template. The installer
// copies it to /etc/snapper/configs/root instead of running "snapper
// create-config", which insists on creating .snapshots as a subvolume
// nested inside @; Osmium keeps snapshots in the top-level @snapshots
// subvolume (mounted at /.snapshots) so a rollback of @ does not take the
// snapshots with it. The copy is the machine's to change (snapper
// set-config edits it in place).
const SnapperTemplate = "/usr/share/snapper/config-templates/osmium"

// SnapperConfD renders /etc/conf.d/snapper, which lists the configs.
func SnapperConfD() string {
	return `# Written by the Osmium installer.
SNAPPER_CONFIGS="` + SnapperConfigName + `"
`
}
