pragma ComponentBehavior: Bound

import QtQuick
import QtQuick.Layouts
import Quickshell
import Quickshell.Io
import Caelestia.Config
import Caelestia.I18n
import qs.components
import qs.components.controls
import qs.services
import qs.modules.nexus.common

// prague Focus modes, iPhone style. The page reads `ivali focus --json` and
// switches with `ivali focus on|off`: the same modes and state as the phone
// app, schedules and iOS Shortcuts. Modes are declared in Nix
// (ivali.services.webUI.focusModes).
PageBase {
    id: root

    title: Tr.tr("Focus")

    property var status: null
    property string error
    property bool busy
    property int durationIndex: 0

    readonly property var active: status?.active ?? null
    readonly property var activeMode: active ? (status.modes ?? []).find(m => m.name === active.mode) ?? null : null
    readonly property list<string> dayNames: [Tr.tr("Sun"), Tr.tr("Mon"), Tr.tr("Tue"), Tr.tr("Wed"), Tr.tr("Thu"), Tr.tr("Fri"), Tr.tr("Sat")]

    // iPhone's "Turn on" choices: [label, extra ivali focus arguments]
    readonly property list<MenuItem> durationItems: [
        MenuItem {
            text: Tr.tr("Until I turn it off")
            icon: "all_inclusive"
            value: []
        },
        MenuItem {
            text: Tr.tr("For 1 hour")
            icon: "timer"
            value: ["--for", "1h"]
        },
        MenuItem {
            text: Tr.tr("Until this evening")
            icon: "wb_twilight"
            value: ["--until", "19:00"]
        },
        MenuItem {
            text: Tr.tr("Until tomorrow morning")
            icon: "wb_sunny"
            value: ["--until", "07:00"]
        }
    ]

    function refresh(): void {
        statusProc.running = false;
        statusProc.running = true;
    }

    function run(args: list<string>): void {
        root.busy = true;
        root.error = "";
        changeProc.command = ["ivali", "--json", "focus", ...args];
        changeProc.running = false;
        changeProc.running = true;
    }

    function toggle(mode: var): void {
        if (root.active?.mode === mode.name)
            run(["off"]);
        else
            run(["on", mode.name, ...(root.durationItems[root.durationIndex].value ?? [])]);
    }

    function describe(m: var): string {
        const parts = [];
        if (m.silence)
            parts.push(m.allow?.length ? Tr.tr("Silences all but %1").arg(m.allow.join(", ")) : Tr.tr("Silences notifications"));
        if (m.keep_awake)
            parts.push(Tr.tr("keeps awake"));
        if (m.game_mode)
            parts.push(Tr.tr("game mode"));
        if (m.brightness)
            parts.push(Tr.tr("brightness %1%").arg(m.brightness));
        if (m.volume !== undefined)
            parts.push(Tr.tr("volume %1%").arg(Math.round(m.volume * 100)));
        if (m.pause_media)
            parts.push(Tr.tr("pauses media"));
        if (m.launch?.length)
            parts.push(Tr.tr("opens %1").arg(m.launch.join(", ")));
        return parts.join(" · ");
    }

    function untilText(): string {
        if (!root.active)
            return "";
        if (!root.active.until)
            return Tr.tr("Until turned off");
        const u = new Date(root.active.until);
        return Tr.tr("Until %1").arg(Qt.formatTime(u, Units.twelveHourClock ? "h:mm a" : "hh:mm"));
    }

    function days(d: var): string {
        if (!d || d.length === 0 || d.length === 7)
            return Tr.tr("Every day");
        if (d.join() === "1,2,3,4,5")
            return Tr.tr("Weekdays");
        if (d.join() === "0,6")
            return Tr.tr("Weekends");
        return d.map(n => root.dayNames[n]).join(" ");
    }

    Component.onCompleted: refresh()

    ColumnLayout {
        anchors.horizontalCenter: parent.horizontalCenter
        anchors.top: parent.top
        width: root.cappedWidth
        spacing: Tokens.spacing.extraSmall / 2

        // PageBase only accepts a single Item child, so helpers live in the layout
        Process {
            id: statusProc

            command: ["ivali", "--json", "focus"]
            stdout: StdioCollector {
                onStreamFinished: {
                    try {
                        root.status = JSON.parse(text);
                    } catch (e) {
                        root.error = Tr.tr("Unexpected reply from ivali: %1").arg(e.message);
                    }
                }
            }
            stderr: StdioCollector {
                id: statusErr
            }
            onExited: exitCode => {
                if (exitCode !== 0)
                    root.error = statusErr.text.trim() || Tr.tr("ivali focus failed (exit %1)").arg(exitCode);
            }
        }

        Process {
            id: changeProc

            stdout: StdioCollector {
                onStreamFinished: {
                    try {
                        const s = JSON.parse(text);
                        root.status = s;
                        if (s.warnings?.length)
                            root.error = Tr.tr("Not applied: %1").arg(s.warnings.join("; "));
                    } catch (e) {}
                }
            }
            stderr: StdioCollector {
                id: changeErr
            }
            onExited: exitCode => {
                root.busy = false;
                if (exitCode !== 0)
                    root.error = changeErr.text.trim() || Tr.tr("ivali focus failed (exit %1)").arg(exitCode);
            }
        }

        // A timed Focus ends on its own; schedules and the iPhone change it too
        Timer {
            interval: 15000
            repeat: true
            running: root.visible
            onTriggered: root.refresh()
        }

        SectionHeader {
            first: true
            text: Tr.tr("Now")
        }

        InfoRow {
            first: true
            last: !root.active
            icon: root.activeMode?.icon ?? "do_not_disturb_off"
            iconColour: root.activeMode ? root.activeMode.color : Colours.palette.m3onSurfaceVariant
            label: root.activeMode ? Tr.tr("%1 Focus on").arg(root.activeMode.label) : Tr.tr("No Focus on")
            value: root.untilText()
            subtext: root.error || (root.active ? ({
                        app: Tr.tr("Turned on from the phone app"),
                        laptop: Tr.tr("Turned on on this laptop"),
                        shortcut: Tr.tr("Turned on from your iPhone"),
                        schedule: Tr.tr("Turned on by a schedule")
                    })[root.active.source] ?? "" : Tr.tr("Urgent notifications always come through"))
        }

        RowButton {
            visible: !!root.active
            last: true
            icon: "do_not_disturb_off"
            text: Tr.tr("Turn off")
            disabled: root.busy
            onClicked: root.run(["off"])
        }

        SectionHeader {
            text: Tr.tr("Modes")
        }

        SelectRow {
            first: true
            label: Tr.tr("Turn on")
            subtext: Tr.tr("How long a mode stays on when you pick it here")
            menuItems: root.durationItems
            active: root.durationItems[root.durationIndex]
            onSelected: item => root.durationIndex = root.durationItems.indexOf(item)
        }

        Repeater {
            model: root.status?.modes ?? []

            RowButton {
                required property var modelData
                required property int index

                last: index === (root.status?.modes?.length ?? 0) - 1
                icon: modelData.icon
                text: modelData.label
                subtext: root.describe(modelData)
                trailingIcon: root.active?.mode === modelData.name ? "check_circle" : ""
                disabled: root.busy
                onClicked: root.toggle(modelData)
            }
        }

        SectionHeader {
            text: Tr.tr("Schedules")
        }

        Repeater {
            model: root.status?.schedules ?? []

            InfoRow {
                required property var modelData
                required property int index

                first: index === 0
                icon: modelData.enabled ? "schedule" : "pause_circle"
                label: ((root.status?.modes ?? []).find(m => m.name === modelData.focus)?.label ?? modelData.focus)
                value: `${modelData.time}–${modelData.end}`
                subtext: modelData.enabled ? root.days(modelData.days) : Tr.tr("Paused")
            }
        }

        InfoRow {
            first: !(root.status?.schedules?.length)
            last: true
            icon: "smartphone"
            label: (root.status?.schedules?.length ?? 0) ? Tr.tr("Edit schedules in the prague app") : Tr.tr("No schedules yet")
            subtext: Tr.tr("prague app → Automate → Schedules: e.g. Sleep 23:00–07:00 on weekdays")
        }

        SectionHeader {
            text: Tr.tr("Share across devices")
        }

        InfoRow {
            first: true
            last: true
            icon: root.status?.shortcut_configured ? "phonelink_ring" : "phonelink_off"
            label: Tr.tr("iPhone Focus")
            value: root.status?.shortcut_configured ? Tr.tr("Syncing") : Tr.tr("Not set up")
            subtext: root.status?.shortcut_configured ? Tr.tr("Your iPhone's Focus switches this laptop's through Shortcuts") : Tr.tr("Set up in the prague app → Focus → Share across devices")
        }
    }
}
