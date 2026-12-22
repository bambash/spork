// The icon set, drawn for Spork (docs/brand.md 3.4): a 20-pixel grid, one
// stroke weight, round caps and joins. Control icons are plain. Brand icons
// are few: the spork, the plate, the ticket, the flame.
//
// An icon is decorative unless it gets a label. A control that shows only an
// icon must give it one.

import type { ReactNode, SVGProps } from "react";

import { ICON_GRID, iconStroke } from "./iconStroke";

/** Props of every icon. */
export interface IconProps extends Omit<SVGProps<SVGSVGElement>, "children"> {
  /** The size in CSS pixels. The default is the 20-pixel grid. */
  readonly size?: number;
  /** A name for assistive technology. Without it the icon is hidden from it. */
  readonly label?: string;
}

/** An icon component. */
export type Icon = (props: IconProps) => ReactNode;

function createIcon(name: string, content: ReactNode): Icon {
  function IconComponent({ size = ICON_GRID, label, ...rest }: IconProps) {
    return (
      <svg
        width={size}
        height={size}
        viewBox={`0 0 ${ICON_GRID} ${ICON_GRID}`}
        fill="none"
        stroke="currentColor"
        strokeWidth={iconStroke(size)}
        strokeLinecap="round"
        strokeLinejoin="round"
        focusable="false"
        data-icon={name}
        {...(label ? { role: "img", "aria-label": label } : { "aria-hidden": true })}
        {...rest}
      >
        {content}
      </svg>
    );
  }
  IconComponent.displayName = `Icon(${name})`;
  return IconComponent;
}

// Control icons.

/** A check mark: done, or chosen. */
export const IconCheck = createIcon("check", <path d="M4.5 10.5 8.25 14.25 15.5 6" />);

/** A cross: close a dialog, dismiss a notice. */
export const IconClose = createIcon("close", <path d="m5.5 5.5 9 9m0-9-9 9" />);

/** A chevron that points down: a list that opens. */
export const IconChevronDown = createIcon(
  "chevron-down",
  <path d="M5.5 7.75 10 12.25l4.5-4.5" />,
);

/** A chevron that points right: the next level. */
export const IconChevronRight = createIcon(
  "chevron-right",
  <path d="M7.75 5.5 12.25 10l-4.5 4.5" />,
);

/** An arrow that points right: go to a page. */
export const IconArrowRight = createIcon(
  "arrow-right",
  <path d="M4 10h12m-4.5-4.5L16 10l-4.5 4.5" />,
);

/** A plus sign: add. */
export const IconPlus = createIcon("plus", <path d="M10 4.5v11M4.5 10h11" />);

/** A minus sign: take away, or a mixed choice. */
export const IconMinus = createIcon("minus", <path d="M4.5 10h11" />);

/**
 * Three dots: more actions. Each dot is a ring so small that the stroke
 * closes it. That makes a dot wider than a line, and it shows at 16 pixels.
 */
export const IconMore = createIcon(
  "more",
  <>
    <circle cx="4.75" cy="10" r="0.4" />
    <circle cx="10" cy="10" r="0.4" />
    <circle cx="15.25" cy="10" r="0.4" />
  </>,
);

/** A magnifying glass: search. */
export const IconSearch = createIcon(
  "search",
  <>
    <circle cx="9" cy="9" r="5.25" />
    <path d="m13 13 3.25 3.25" />
  </>,
);

/** Two sheets: copy. */
export const IconCopy = createIcon(
  "copy",
  <>
    <rect x="7.25" y="7.25" width="9" height="9" rx="1.5" />
    <path d="M4 12.75V5.5A1.5 1.5 0 0 1 5.5 4h7.25" />
  </>,
);

/** An arrow into a tray: download. */
export const IconDownload = createIcon(
  "download",
  <path d="M10 3.75v8.75M6.25 8.75 10 12.5l3.75-3.75M4.25 16.25h11.5" />,
);

/** Load: start a model. */
export const IconLoad = createIcon("load", <path d="M7 4.75 15 10l-8 5.25Z" />);

/** Unload: take a model out of memory. */
export const IconUnload = createIcon(
  "unload",
  <path d="M10 4.5 15.5 11.5h-11ZM4.5 15.25h11" />,
);

/** Settings: the sliders of a model's launch settings. */
export const IconSliders = createIcon("sliders", <path d="M4.5 6h11M4.5 14h11M7.5 4.5v3M12.5 12.5v3" />);

/** Favorite: a star. A pressed star is filled by the CSS of its button, not by the icon. */
export const IconStar = createIcon(
  "star",
  <path d="M10 3.75 11.53 7.9 15.94 8.07 12.47 10.8 13.67 15.06 10 12.6 6.33 15.06 7.53 10.8 4.06 8.07 8.47 7.9Z" />,
);

/** A square: stop what is running. */
export const IconStop = createIcon("stop", <rect x="5" y="5" width="10" height="10" rx="1.5" />);

/** A box with a lid: a model. */
export const IconModel = createIcon(
  "model",
  <path d="M10 3.25 16 6.5v7l-6 3.25L4 13.5v-7ZM4 6.5l6 3.25 6-3.25M10 9.75v7" />,
);

/** Two sliders: the settings of a conversation. */
export const IconSettings = createIcon(
  "settings",
  <>
    <path d="M3 6.25h3.25M10.75 6.25H17M3 13.75h7.25M14.75 13.75H17" />
    <circle cx="8.25" cy="6.25" r="1.75" />
    <circle cx="12.75" cy="13.75" r="1.75" />
  </>,
);

/** An arrow that points up: send a message. */
export const IconSend = createIcon("send", <path d="M10 15.5V4.5M5.25 9.25 10 4.5l4.75 4.75" />);

/** An arrow that points down: go to the end. */
export const IconArrowDown = createIcon("arrow-down", <path d="M10 4.5v11M5.25 10.75 10 15.5l4.75-4.75" />);

/** An arrow that goes round: try again. */
export const IconRetry = createIcon(
  "retry",
  <path d="M15.75 10a5.75 5.75 0 1 1-1.68-4.07M14.5 2.9v3.5H11" />,
);

/** An arrow that turns back: undo. */
export const IconUndo = createIcon(
  "undo",
  <path d="M7.25 4.75 3.75 8.25l3.5 3.5M3.75 8.25h8a4 4 0 0 1 0 8H8.5" />,
);

/** An arrow out of a box: a link that leaves the workbench. */
export const IconExternal = createIcon(
  "external",
  <path d="M8.5 5h-3A1.5 1.5 0 0 0 4 6.5v8A1.5 1.5 0 0 0 5.5 16h8a1.5 1.5 0 0 0 1.5-1.5v-3M11.25 4H16v4.75M16 4l-6.5 6.5" />,
);

/** Three lines: open the navigation. */
export const IconNavigation = createIcon("navigation", <path d="M4 6h12M4 10h12M4 14h12" />);

/** The service bell: the notifications. */
export const IconBell = createIcon("bell", <path d="M3.5 15h13M5 15a5 5 0 0 1 10 0M10 10V8.5M8.5 8.5h3" />);

// Status icons. Each status has its own outline, so it reads without colour.

/** Good: a tick in a circle. */
export const IconSuccess = createIcon(
  "success",
  <>
    <circle cx="10" cy="10" r="7.25" />
    <path d="m6.75 10.25 2.25 2.25 4.25-4.75" />
  </>,
);

/** Caution: an exclamation mark in a triangle. */
export const IconCaution = createIcon(
  "caution",
  <path d="M10 3.5 17.25 16H2.75ZM10 8.25v3.5m0 2.5h.01" />,
);

/** Failure: a cross in an octagon. */
export const IconFailure = createIcon(
  "failure",
  <path d="M7.1 3h5.8L17 7.1v5.8L12.9 17H7.1L3 12.9V7.1ZM7.5 7.5l5 5m0-5-5 5" />,
);

/** Information: the letter i in a circle. */
export const IconInfo = createIcon(
  "info",
  <>
    <circle cx="10" cy="10" r="7.25" />
    <path d="M10 9.25v4.5m0-7.25h.01" />
  </>,
);

/** Neutral: a state that is neither good nor bad, such as stopped. */
export const IconNeutral = createIcon("neutral", <circle cx="10" cy="10" r="3.25" />);

/** Waiting: queued or in progress. */
export const IconWaiting = createIcon(
  "waiting",
  <>
    <circle cx="10" cy="10" r="7.25" />
    <path d="M10 6v4l2.75 1.75" />
  </>,
);

// Brand icons.

/** The spork: a bowl with three short tines, tilted like the mark. */
export const IconSpork = createIcon(
  "spork",
  <g transform="rotate(20 10 10)">
    <path d="M6.25 2.5v3.75c0 3.4 1.6 5.75 3.75 5.75s3.75-2.35 3.75-5.75V2.5M6.25 5.75h7.5M10 2.5v3.25M10 12v5.5" />
  </g>,
);

/** The plate: memory, and what fits on it. */
export const IconPlate = createIcon(
  "plate",
  <>
    <circle cx="10" cy="10" r="7.25" />
    <circle cx="10" cy="10" r="4" />
  </>,
);

/** The ticket: an order, with its perforated top edge. */
export const IconTicket = createIcon(
  "ticket",
  <path d="M5 4.5a1.25 1.25 0 0 0 2.5 0 1.25 1.25 0 0 0 2.5 0 1.25 1.25 0 0 0 2.5 0 1.25 1.25 0 0 0 2.5 0v12H5ZM7.75 9.75h4.5m-4.5 3h3" />,
);

/** The flame: live work. */
export const IconFlame = createIcon(
  "flame",
  <path d="M10 17.25a5 5 0 0 1-5-5c0-2.75 2-4 2.5-6.25 1.25 1 1.75 2 2 3 1-1.75 1.25-4 .5-6.25 2.75 1.75 5 5.25 5 9.5a5 5 0 0 1-5 5Z" />,
);
