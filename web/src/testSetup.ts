import { configure } from "@solidjs/testing-library";
import { flush } from "solid-js";

// A browser runs pending microtasks between user events. Synthetic events
// in a synchronous test otherwise see the previous Solid render.
configure({
  eventWrapper(dispatch) {
    const result = dispatch();
    flush();
    return result;
  },
});
