"use client";

import type { ReactNode } from "react";
import {
  Tabs,
  TabsContent,
  TabsList,
  TabsTrigger,
} from "@multica/ui/components/ui/tabs";

/**
 * The Multica CLI install commands, one per platform family.
 *
 * Three surfaces render install instructions — the runtimes "add computer"
 * dialog, onboarding's CLI card, and the landing download page. They read the
 * commands from here instead of each hardcoding a string, which is how Windows
 * silently went missing from all of them while scripts/install.ps1 sat in the
 * repo. The scripts' own headers are the source of truth.
 */
export const CLI_INSTALL_COMMANDS = {
  macosLinux:
    "curl -fsSL https://raw.githubusercontent.com/multica-ai/multica/main/scripts/install.sh | bash",
  windows:
    "irm https://raw.githubusercontent.com/multica-ai/multica/main/scripts/install.ps1 | iex",
} as const;

export type CliInstallPlatform = keyof typeof CLI_INSTALL_COMMANDS;
export type CliInstallPlatformChoice = "appleSilicon" | "linux" | CliInstallPlatform;

/** Tab order. macOS / Linux stays first so the default matches the old single command. */
const PLATFORMS = [
  "macosLinux",
  "windows",
] as const satisfies readonly CliInstallPlatform[];

export interface CliInstallCommandLabels {
  /** Accessible name for the platform switch. */
  group: string;
  macosLinux: string;
  windows: string;
}

/**
 * Platform switch for the install command, built on the shared Tabs primitive
 * so tab semantics and arrow-key navigation come for free.
 *
 * The switch is the only shared UI: `children` receives the selected command
 * and renders it, so each surface keeps its own command row — the product
 * surfaces their token-styled row with an icon copy button, the landing page
 * its marketing palette with a spelled-out one.
 */
export function CliInstallCommand({
  labels,
  classNames,
  appleSilicon,
  linux,
  windows,
  onPlatformChange,
  children,
}: {
  labels: CliInstallCommandLabels;
  /** Palette overrides for surfaces that do not use the product tokens. */
  classNames?: { list?: string; trigger?: string };
  appleSilicon?: { label: string; command: string };
  /** Self-hosted Linux tab, shown after the macOS / Linux tab. */
  linux?: { label: string; command: string };
  windows?: { command: string };
  onPlatformChange?: (platform: CliInstallPlatformChoice) => void;
  children: (command: string) => ReactNode;
}) {
  const platforms: readonly CliInstallPlatformChoice[] = [
    ...(appleSilicon ? (["appleSilicon"] as const) : []),
    ...PLATFORMS.slice(0, 1),
    ...(linux ? (["linux"] as const) : []),
    ...PLATFORMS.slice(1),
  ];
  return (
    <Tabs
      defaultValue={platforms[0]}
      onValueChange={(value) => onPlatformChange?.(value as CliInstallPlatformChoice)}
    >
      <TabsList
        aria-label={labels.group}
        activateOnFocus
        className={classNames?.list}
      >
        {platforms.map((platform) => (
          <TabsTrigger
            key={platform}
            value={platform}
            className={classNames?.trigger}
          >
            {platform === "appleSilicon"
              ? appleSilicon?.label
              : platform === "linux"
                ? linux?.label
                : labels[platform]}
          </TabsTrigger>
        ))}
      </TabsList>
      {platforms.map((platform) => (
        <TabsContent key={platform} value={platform}>
          {platform === "appleSilicon"
            ? appleSilicon && children(appleSilicon.command)
            : platform === "linux"
              ? linux && children(linux.command)
            : platform === "windows" && windows
              ? children(windows.command)
            : children(CLI_INSTALL_COMMANDS[platform])}
        </TabsContent>
      ))}
    </Tabs>
  );
}
