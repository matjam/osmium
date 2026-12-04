package plan

// SnapperConfigName is the snapper config for the root (@) subvolume.
const SnapperConfigName = "root"

// SnapperRootConfig renders /etc/snapper/configs/root. Writing it directly
// replaces "snapper create-config", which insists on creating .snapshots
// as a subvolume nested inside @; Osmium keeps snapshots in the top-level
// @snapshots subvolume (mounted at /.snapshots) so a rollback of @ does not
// take the snapshots with it.
//
// Snapshots come from snap-pac (before and after every pacman transaction)
// and are kept by number. Timeline snapshots are off: root changes almost
// only through pacman, and homes are homed images with their own
// encryption, outside @.
func SnapperRootConfig() string {
	return `# Written by the Osmium installer. See snapper-configs(5).
SUBVOLUME="/"
FSTYPE="btrfs"
QGROUP=""
SPACE_LIMIT="0.5"
FREE_LIMIT="0.2"
ALLOW_USERS=""
ALLOW_GROUPS="wheel"
SYNC_ACL="yes"
BACKGROUND_COMPARISON="yes"
NUMBER_CLEANUP="yes"
NUMBER_MIN_AGE="3600"
NUMBER_LIMIT="20"
NUMBER_LIMIT_IMPORTANT="10"
TIMELINE_CREATE="no"
TIMELINE_CLEANUP="yes"
TIMELINE_MIN_AGE="3600"
TIMELINE_LIMIT_HOURLY="0"
TIMELINE_LIMIT_DAILY="0"
TIMELINE_LIMIT_WEEKLY="0"
TIMELINE_LIMIT_MONTHLY="0"
TIMELINE_LIMIT_QUARTERLY="0"
TIMELINE_LIMIT_YEARLY="0"
EMPTY_PRE_POST_CLEANUP="yes"
EMPTY_PRE_POST_MIN_AGE="3600"
`
}

// SnapperConfD renders /etc/conf.d/snapper, which lists the configs.
func SnapperConfD() string {
	return `# Written by the Osmium installer.
SNAPPER_CONFIGS="` + SnapperConfigName + `"
`
}
