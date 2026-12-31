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

// Notifications & privacy: which apps pop up (per app, iPhone's "Deliver
// quietly"), Do Not Disturb, the Focus modes' allowed apps, and the lock
// screen, unlock methods and history this laptop keeps.
PageBase {
    id: root

    title: Tr.tr("Notifications & privacy")

    property var focusStatus: null
    property bool hasFprint
    property bool hasHowdy

    function clearClipboard(): void {
        Quickshell.execDetached(["cliphist", "wipe"]);
        Toaster.toast(Tr.tr("Clipboard history cleared"), "", "content_paste_off");
    }

    ColumnLayout {
        anchors.horizontalCenter: parent.horizontalCenter
        anchors.top: parent.top
        width: root.cappedWidth
        spacing: Tokens.spacing.extraSmall / 2

        // PageBase only accepts a single Item child, so helpers live in the layout
        Process {
            running: true
            command: ["ivali", "--json", "focus"]
            stdout: StdioCollector {
                onStreamFinished: {
                    try {
                        root.focusStatus = JSON.parse(text);
                    } catch (e) {}
                }
            }
        }

        Process {
            running: true
            command: ["sh", "-c", "command -v fprintd-list >/dev/null && echo fprint; command -v howdy >/dev/null && echo howdy; true"]
            stdout: StdioCollector {
                onStreamFinished: {
                    root.hasFprint = text.includes("fprint");
                    root.hasHowdy = text.includes("howdy");
                }
            }
        }

        SectionHeader {
            first: true
            text: Tr.tr("Do Not Disturb")
        }

        ToggleRow {
            first: true
            last: true
            text: Notifs.focus ? Tr.tr("%1 Focus").arg(Notifs.focus) : Tr.tr("Do Not Disturb")
            subtext: Tr.tr("Silences popups; notifications still collect in the list. Urgent ones always come through")
            checked: Notifs.dnd
            onToggled: Notifs.dnd = checked
        }

        SectionHeader {
            text: Tr.tr("Apps")
        }

        Repeater {
            model: Notifs.knownApps

            ToggleRow {
                required property string modelData
                required property int index

                first: index === 0
                last: index === Notifs.knownApps.length - 1
                text: modelData
                subtext: Notifs.isQuiet(modelData) ? Tr.tr("Delivered quietly: into the list, no popup") : Tr.tr("Pops up")
                checked: !Notifs.quietApps.split(",").includes(modelData.toLowerCase())
                onToggled: Notifs.setQuiet(modelData, !checked)
            }
        }

        InfoRow {
            visible: Notifs.knownApps.length === 0
            first: true
            last: true
            icon: "notifications_none"
            label: Tr.tr("No apps have notified yet")
            subtext: Tr.tr("Apps appear here after their first notification")
        }

        SectionHeader {
            text: Tr.tr("Allowed during Focus")
        }

        Repeater {
            model: (root.focusStatus?.modes ?? []).filter(m => m.silence)

            InfoRow {
                required property var modelData
                required property int index

                first: index === 0
                last: index === (root.focusStatus?.modes ?? []).filter(m => m.silence).length - 1
                icon: modelData.icon
                label: modelData.label
                value: modelData.allow?.length ? modelData.allow.join(", ") : Tr.tr("None")
                subtext: Tr.tr("Plus urgent notifications · set in Nix (focusModes.%1.allow)").arg(modelData.name)
            }
        }

        SectionHeader {
            text: Tr.tr("Lock screen")
        }

        RowButton {
            first: true
            icon: "lock"
            text: Tr.tr("Lock now")
            onClicked: Quickshell.execDetached(["caelestia", "shell", "lock", "lock"])
        }

        ToggleRow {
            text: Tr.tr("Lock before sleeping")
            checked: GlobalConfig.general.idle.lockBeforeSleep
            onToggled: GlobalConfig.general.idle.lockBeforeSleep = checked
        }

        ToggleRow {
            text: Tr.tr("Fingerprint unlock")
            subtext: root.hasFprint ? Tr.tr("Uses fprintd; enrol with fprintd-enroll") : Tr.tr("fprintd is not installed")
            enabled: root.hasFprint
            checked: GlobalConfig.lock.enableFprint
            onToggled: GlobalConfig.lock.enableFprint = checked
        }

        ToggleRow {
            last: true
            text: Tr.tr("Face unlock")
            subtext: root.hasHowdy ? Tr.tr("Uses Howdy") : Tr.tr("Howdy is not installed")
            enabled: root.hasHowdy
            checked: GlobalConfig.lock.enableHowdy
            onToggled: GlobalConfig.lock.enableHowdy = checked
        }

        SectionHeader {
            text: Tr.tr("History")
        }

        RowButton {
            first: true
            icon: "clear_all"
            text: Tr.tr("Clear notifications")
            subtext: Tr.tr("%1 in the list").arg(Notifs.notClosed.length)
            onClicked: Quickshell.execDetached(["caelestia", "shell", "notifs", "clear"])
        }

        RowButton {
            last: true
            icon: "content_paste_off"
            text: Tr.tr("Clear clipboard history")
            subtext: Tr.tr("Everything cliphist has kept")
            onClicked: root.clearClipboard()
        }
    }
}
