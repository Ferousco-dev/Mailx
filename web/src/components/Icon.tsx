import { HugeiconsIcon } from "@hugeicons/react";
import type { ComponentProps } from "react";

type Props = Omit<ComponentProps<typeof HugeiconsIcon>, "className"> & { className?: string };

/** Every icon goes through here. Hugeicons only. */
export default function Icon({ size = 18, strokeWidth = 1.8, className, ...rest }: Props) {
  return (
    <HugeiconsIcon size={size} strokeWidth={strokeWidth} className={className ? `icon ${className}` : "icon"} aria-hidden="true" {...rest} />
  );
}
