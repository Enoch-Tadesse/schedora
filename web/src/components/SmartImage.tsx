import type { ImgHTMLAttributes } from "react";

import { useLowBandwidth } from "../app/contexts";
import { messages } from "../lib/messages";

export interface SmartImageProps extends ImgHTMLAttributes<HTMLImageElement> {
  alt: string;
  /** Keep the image's space in low-bandwidth mode with a short note instead of removing it. */
  placeholder?: boolean;
}

/** Images are omitted in low-bandwidth mode and lazy-loaded otherwise (UFS §2.7). */
export function SmartImage({ placeholder = false, alt, width, height, style, ...rest }: SmartImageProps) {
  const { enabled } = useLowBandwidth();
  if (enabled) {
    return placeholder ? (
      <span className="image-omitted" style={{ width, height, ...style }}>
        {messages.imageHidden}
      </span>
    ) : null;
  }
  return <img {...rest} alt={alt} width={width} height={height} style={style} loading="lazy" decoding="async" />;
}
