import { useCallback, useEffect, useRef, useState } from "react";

import { locate, type LocationProblem, type Position } from "../../lib/geolocation";

/**
 * Finds the device's position. The answer can take many seconds, so it is
 * dropped once the screen is gone or something else was chosen (cancel).
 */
export function useLocate(onAnswer: (answer: Position | LocationProblem) => void) {
  const [locating, setLocating] = useState(false);
  const request = useRef(0);

  const cancel = useCallback(() => {
    request.current += 1;
    setLocating(false);
  }, []);
  useEffect(
    () => () => {
      request.current += 1;
    },
    [],
  );

  const start = async () => {
    request.current += 1;
    const mine = request.current;
    setLocating(true);
    const answer = await locate();
    if (request.current === mine) {
      setLocating(false);
      onAnswer(answer);
    }
  };
  return { locating, start, cancel };
}
