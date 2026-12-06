import { describe, it } from "node:test";
import assert from "node:assert/strict";
import { installReactRenderProbe } from "./browser.mjs";

async function setupProbeWindow() {
  const prevWindow = globalThis.window;
  const mockWindow = {};
  globalThis.window = mockWindow;

  let initScript = null;
  await installReactRenderProbe({
    addInitScript(fn) {
      initScript = fn;
    },
  });
  initScript();

  return {
    win: mockWindow,
    restore() {
      if (prevWindow === undefined) {
        delete globalThis.window;
      } else {
        globalThis.window = prevWindow;
      }
    },
  };
}

describe("installReactRenderProbe Fiber-instance isolation", () => {
  it("does not blame an untouched sibling sharing the same fiber.type", async () => {
    const { win, restore } = await setupProbeWindow();
    try {
      function MetricCard() {}

      const cpuFiber = { tag: 0, type: MetricCard, flags: 1, child: null, sibling: null, alternate: null };
      const memFiber = { tag: 0, type: MetricCard, flags: 0, child: null, sibling: null, alternate: null };
      cpuFiber.sibling = memFiber;
      const rootFiber = { tag: 3, type: null, flags: 0, child: cpuFiber, sibling: null, alternate: null };

      win.__rrsiTargetFibers = new Set([memFiber]);
      win.__rrsiTargetFiberRenders = 0;
      win.__rrsiTotalCommits = 0;
      win.__rrsiRecordingRenders = true;

      win.__REACT_DEVTOOLS_GLOBAL_HOOK__.onCommitFiberRoot(1, { current: rootFiber });

      assert.equal(win.__rrsiTotalCommits, 1);
      assert.equal(win.__rrsiTargetFiberRenders, 0);
    } finally {
      restore();
    }
  });

  it("counts renders when the watched instance or its double-buffered alternate performs work", async () => {
    const { win, restore } = await setupProbeWindow();
    try {
      function MetricCard() {}

      const cpuFiber = { tag: 0, type: MetricCard, flags: 0, child: null, sibling: null, alternate: null };
      const memMountFiber = { tag: 0, type: MetricCard, flags: 0, child: null, sibling: null, alternate: null };

      // Watched after initial mount when alternate is still null
      win.__rrsiTargetFibers = new Set([memMountFiber]);
      win.__rrsiTargetFiberRenders = 0;
      win.__rrsiTotalCommits = 0;
      win.__rrsiRecordingRenders = true;

      // Commit 1: React lazily creates workInProgress alternate for memMountFiber with PerformedWork (flags = 1)
      const memAlternate = { tag: 0, type: MetricCard, flags: 1, child: null, sibling: null, alternate: memMountFiber };
      memMountFiber.alternate = memAlternate;
      cpuFiber.sibling = memAlternate;
      const root1 = { tag: 3, type: null, flags: 0, child: cpuFiber, sibling: null, alternate: null };
      win.__REACT_DEVTOOLS_GLOBAL_HOOK__.onCommitFiberRoot(1, { current: root1 });

      assert.equal(win.__rrsiTargetFiberRenders, 1);
      assert.equal(win.__rrsiTargetFibers.has(memAlternate), true);

      // Commit 2: Swaps back to memMountFiber with PerformedWork (flags = 1)
      memMountFiber.flags = 1;
      cpuFiber.sibling = memMountFiber;
      const root2 = { tag: 3, type: null, flags: 0, child: cpuFiber, sibling: null, alternate: null };
      win.__REACT_DEVTOOLS_GLOBAL_HOOK__.onCommitFiberRoot(1, { current: root2 });

      assert.equal(win.__rrsiTotalCommits, 2);
      assert.equal(win.__rrsiTargetFiberRenders, 2);
    } finally {
      restore();
    }
  });
});
