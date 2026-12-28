import type { Confidence } from "../api";

/** What the levels of confidence are called, the surest first. */
export const confidences: Record<Confidence, { label: string; title: string }> = {
  exact: { label: "certain", title: "Declarations in the code determine the target." },
  import: { label: "likely", title: "Found through imports, includes or declared types." },
  name: { label: "guess", title: "Only the name matches; the type of the receiver is not known." },
};
