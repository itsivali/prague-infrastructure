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

// Phone & control plane: the prague phone app from the laptop's side, read
// from `ivali phone --json` (the API's state directory): whether the API
// runs, its address, iPhone Focus sync, schedules, recent jobs, and job
// pushes to the phone on or off (`ivali phone alerts on|off`).
PageBase {
    id: root

    title: Tr.tr("Phone & control plane")

    property var status: null
    property string error
    property bool busy

    function refresh(): void {
        statusProc.command = ["ivali", "--json", "phone"];
        statusProc.running = false;
        statusProc.running = true;
    }

    function setAlerts(on: bool): void {
        root.busy = true;
        statusProc.command = ["ivali", "--json", "phone", "alerts", on ? "on" : "off"];
        statusProc.running = false;
        statusProc.running = true;
    }

    function when(iso: string): string {
        const d = new Date(iso);
        const mins = Math.round((Date.now() - d.getTime()) / 60000);
        if (mins < 1)
            return Tr.tr("just now");
        if (mins < 60)
            return Tr.tr("%1 min ago").arg(mins);
        if (mins < 1440)
            return Tr.tr("%1 h ago").arg(Math.round(mins / 60));
        return Qt.formatDate(d, "d MMM");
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

            stdout: StdioCollector {
                onStreamFinished: {
                    try {
                        root.status = JSON.parse(text);
                        root.error = "";
                    } catch (e) {
                        root.error = Tr.tr("Unexpected reply from ivali: %1").arg(e.message);
                    }
                }
            }
            stderr: StdioCollector {
                id: statusErr
            }
            onExited: exitCode => {
                root.busy = false;
                if (exitCode !== 0)
                    root.error = statusErr.text.trim() || Tr.tr("ivali phone failed (exit %1)").arg(exitCode);
            }
        }

        Timer {
            interval: 20000
            repeat: true
            running: root.visible
            onTriggered: root.refresh()
        }

        SectionHeader {
            first: true
            text: Tr.tr("Control plane")
        }

        InfoRow {
            first: true
            icon: root.status?.api === "active" ? "cloud_done" : "cloud_off"
            iconColour: root.status && root.status.api !== "active" ? Colours.palette.m3error : Colours.palette.m3onSurfaceVariant
            label: Tr.tr("API")
            value: root.status?.api ?? "…"
            subtext: root.error || Tr.tr("operations-web-ui.service: the phone app, schedules, Shortcuts")
        }

        RowButton {
            last: true
            icon: "smartphone"
            text: Tr.tr("Open the phone app")
            subtext: root.status?.app_url || Tr.tr("Tailscale Serve is not configured")
            trailingIcon: root.status?.app_url ? "open_in_new" : ""
            disabled: !root.status?.app_url
            onClicked: Qt.openUrlExternally(root.status.app_url)
        }

        SectionHeader {
            text: Tr.tr("Alerts")
        }

        ToggleRow {
            first: true
            text: Tr.tr("Push finished jobs to the phone")
            subtext: root.status?.push_topic ? Tr.tr("Failures, long jobs and scheduled runs, to ntfy topic %1. Deploy and health alerts are always sent").arg(root.status.push_topic) : Tr.tr("ntfy is not configured")
            checked: root.status?.job_alerts ?? true
            enabled: !root.busy && !!root.status
            onToggled: root.setAlerts(checked)
        }

        InfoRow {
            last: true
            icon: root.status?.shortcut_configured ? "phonelink_ring" : "phonelink_off"
            label: Tr.tr("iPhone Focus sync")
            value: root.status?.shortcut_configured ? Tr.tr("Set up") : Tr.tr("Not set up")
            subtext: Tr.tr("Set up in the phone app → Focus → Share across devices")
        }

        SectionHeader {
            text: Tr.tr("Automation")
        }

        InfoRow {
            first: true
            last: true
            icon: "schedule"
            label: Tr.tr("Schedules")
            value: `${root.status?.schedules ?? "…"}`
            subtext: Tr.tr("Focus windows and routines, edited in the phone app → Automate")
        }

        SectionHeader {
            text: Tr.tr("Recent jobs")
        }

        Repeater {
            model: root.status?.jobs ?? []

            InfoRow {
                required property var modelData
                required property int index

                first: index === 0
                last: index === (root.status?.jobs?.length ?? 0) - 1
                icon: modelData.state === "succeeded" ? "check_circle" : modelData.state === "failed" || modelData.state === "interrupted" ? "error" : "pending"
                iconColour: modelData.state === "failed" || modelData.state === "interrupted" ? Colours.palette.m3error : Colours.palette.m3onSurfaceVariant
                label: modelData.detail ? `${modelData.kind}: ${modelData.detail}` : modelData.kind
                value: root.when(modelData.created)
                subtext: `${modelData.state} · ${modelData.actor}`
            }
        }

        InfoRow {
            visible: (root.status?.jobs?.length ?? 0) === 0
            first: true
            last: true
            icon: "history"
            label: Tr.tr("No jobs yet")
        }
    }
}
