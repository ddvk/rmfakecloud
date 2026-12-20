import { act } from "react";
import { createRoot } from "react-dom/client";
// These tests run in jsdom, which applies no stylesheets and does no layout.
// They check the page's own decisions (which panel is shown, inline sizes and
// scrolling), not the final geometry on a real phone; inline styles and the
// history settings stand in for the layout jsdom can't do.
import { BrowserRouter, MemoryRouter, Route } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

// useAuthContext reads the logged-in user once, when it's first imported.
vi.hoisted(() => {
  localStorage.setItem("currentUser", JSON.stringify({ UserID: "tester", Roles: ["User"] }));
});

import { AuthProvider } from "../../common/useAuthContext";
import DocumentList from "./index";

const MODIFIED = "2026-01-01T00:00:00Z";

vi.mock("../../services/api.service", () => ({
  default: {
    listDocument: vi.fn(async () => ({
      Entries: [
        { id: "doc-a", name: "Alpha", type: "pdf", lastModified: MODIFIED },
        { id: "doc-b", name: "Bravo", type: "pdf", lastModified: MODIFIED },
        {
          id: "folder-c",
          name: "Folder",
          isFolder: true,
          lastModified: MODIFIED,
          children: [{ id: "doc-c", name: "Charlie", type: "pdf", lastModified: MODIFIED }],
        },
      ],
      Trash: [{ id: "doc-d", name: "Deleted", type: "pdf", lastModified: MODIFIED }],
    })),
  },
}));

// The real viewer needs pdf.js and a canvas, which jsdom doesn't have.
vi.mock("react-pdf", () => ({
  pdfjs: { PDFWorker: class {}, GlobalWorkerOptions: {} },
  Document: ({ children }) => <div data-testid="pdf-document">{children}</div>,
  Page: ({ width, height }) => (
    <div data-testid="pdf-page" data-width={width} data-height={height} />
  ),
}));

// Bootstrap's md breakpoint: the page shows two columns from 768px up.
// A screen whose width can change, as when a phone or tablet is rotated.
let screenWidth;
let mediaListeners = [];
function queryMatches(query) {
  const min = /min-width:\s*([\d.]+)px/.exec(query);
  const max = /max-width:\s*([\d.]+)px/.exec(query);
  return (!min || screenWidth >= Number(min[1])) && (!max || screenWidth <= Number(max[1]));
}
function setScreenWidth(width) {
  screenWidth = width;
  mediaListeners = [];
  window.matchMedia = (query) => {
    const list = {
      get matches() {
        return queryMatches(query);
      },
      media: query,
      addEventListener(type, fn) {
        mediaListeners.push({ query, fn });
      },
      removeEventListener(type, fn) {
        mediaListeners = mediaListeners.filter((l) => l.fn !== fn);
      },
    };
    return list;
  };
}
async function rotateTo(width) {
  screenWidth = width;
  await act(async () => {
    for (const { query, fn } of [...mediaListeners]) fn({ matches: queryMatches(query), media: query });
  });
  await settle();
}

let container;
let root;
let history;
let scrollY = 0;
const VIEWER_TOP = 900;
const realGetBoundingClientRect = Element.prototype.getBoundingClientRect;

// The browser's own history (rather than an in-memory one) gives the first
// page loaded no history key, as in a real browser.
async function renderAt(path, { browserHistory = false } = {}) {
  container = document.createElement("div");
  document.body.appendChild(container);
  root = createRoot(container);
  const routes = (
    <>
      <Route path="/documents/:itemId?" component={DocumentList} />
      <Route path="/connect" render={() => <div>Another page</div>} />
      <Route
        render={(props) => {
          history = props.history;
          return null;
        }}
      />
    </>
  );
  if (browserHistory) window.history.replaceState(null, "", path);
  await act(async () => {
    root.render(
      <AuthProvider>
        {browserHistory ? (
          <BrowserRouter>{routes}</BrowserRouter>
        ) : (
          <MemoryRouter initialEntries={[path]}>{routes}</MemoryRouter>
        )}
      </AuthProvider>,
    );
  });
  await settle();
}

const settle = () => act(() => new Promise((r) => setTimeout(r, 0)));

// Hidden elements (the hidden attribute, or inside a hidden parent) count as
// not shown, as they would for a user.
const isShown = (el) => !!el && !el.closest("[hidden]");
const tree = () => container.querySelector('[role="tree"]');
const ROW_HEIGHT = 36; // the tree's rowHeight
const treeRows = () => container.querySelectorAll('[role="treeitem"]').length;
const pageBox = () => container.querySelector(".container-fluid");
const columns = () => [...container.querySelectorAll(".row > [class*='col']")];
const pdfPage = () => container.querySelector('[data-testid="pdf-page"]');
// The folder view: its toolbar, and the rows of its table.
const folderView = () =>
  [...container.querySelectorAll("button")].find((b) => b.textContent.trim() === "Create Folder");
const tableRow = (name) =>
  [...container.querySelectorAll(".filelist-item")].find((row) => row.textContent.includes(name));
const viewer = () => container.querySelector('[data-testid="pdf-document"]');
const treeItem = (name) =>
  [...container.querySelectorAll('[role="treeitem"]')].find((el) => el.textContent.trim() === name);
const viewerTitle = () => {
  const buttons = [...container.querySelectorAll(".navbar button")];
  return buttons.map((b) => b.textContent.trim()).filter(Boolean).pop();
};

async function tap(el) {
  expect(el, "element to tap").toBeTruthy();
  // A finger on a tree row lands on its name, inside the row.
  const target = el.querySelector(".treeitem-nodename") ?? el;
  await act(async () => target.click());
  await settle();
}

async function navigate(fn) {
  await act(async () => fn(history));
  await settle();
}

beforeEach(() => {
  globalThis.IS_REACT_ACT_ENVIRONMENT = true;
  // Report a fixed size for anything observed, as a browser would.
  globalThis.ResizeObserver = class {
    constructor(callback) {
      this.callback = callback;
    }
    observe(el) {
      this.callback([{ target: el, contentBoxSize: [{ inlineSize: 360, blockSize: 600 }] }]);
    }
    unobserve() {}
    disconnect() {}
  };
  // jsdom doesn't scroll or lay out; record the page's scroll position, and
  // put the viewer column VIEWER_TOP down the page, everything else at its top.
  scrollY = 0;
  // jsdom's history has no scrollRestoration; a browser's starts as "auto".
  window.history.scrollRestoration = "auto";
  Element.prototype.getBoundingClientRect = function () {
    const top = (this.classList.contains("col-md-8") ? VIEWER_TOP : 0) - scrollY;
    return { top, bottom: top, left: 0, right: 0, width: 0, height: 0, x: 0, y: top };
  };
  Object.defineProperty(window, "scrollY", { configurable: true, get: () => scrollY });
  window.scrollTo = (x, y) => {
    scrollY = typeof x === "object" ? x.top : y;
  };
});

afterEach(async () => {
  await act(async () => root.unmount());
  container.remove();
  Element.prototype.getBoundingClientRect = realGetBoundingClientRect;
});

describe("Documents page on a phone-sized screen", () => {
  beforeEach(() => setScreenWidth(402)); // iPhone 17 Pro, portrait

  it("shows the file list and no viewer at first", async () => {
    await renderAt("/documents");
    expect(isShown(tree())).toBe(true);
    expect(isShown(viewer())).toBe(false);
  });

  it("opening a file shows only the PDF, not the list", async () => {
    await renderAt("/documents");
    await tap(treeItem("Alpha"));
    expect(history.location.pathname).toBe("/documents/doc-a");
    expect(isShown(viewer())).toBe(true);
    expect(isShown(tree())).toBe(false);
  });

  it("the back button returns to the list", async () => {
    await renderAt("/documents");
    await tap(treeItem("Alpha"));
    await navigate((h) => h.goBack());
    expect(history.location.pathname).toBe("/documents");
    expect(isShown(tree())).toBe(true);
    expect(isShown(viewer())).toBe(false);
  });

  it("going back from one file to another shows the earlier file", async () => {
    await renderAt("/documents/doc-a");
    await navigate((h) => h.push("/documents/doc-b"));
    expect(viewerTitle()).toBe("Bravo");
    await navigate((h) => h.goBack());
    expect(history.location.pathname).toBe("/documents/doc-a");
    expect(isShown(viewer())).toBe(true);
    expect(viewerTitle()).toBe("Alpha");
  });

  it("the list is as tall as its rows, and the page itself scrolls", async () => {
    await renderAt("/documents");
    // My Files, Alpha, Bravo, Folder, Trash
    expect(treeRows()).toBe(5);
    expect(tree().style.height).toBe(`${5 * ROW_HEIGHT}px`);
    // No scroll box of its own: the page grows and the browser scrolls it.
    expect(pageBox().style.height).toBe("auto");
    expect(pageBox().style.overflow).toBe("visible");
    for (const col of columns()) expect(col.style.height).toBe("auto");
  });

  it("shows the My Files table below the list", async () => {
    await renderAt("/documents");
    expect(isShown(folderView())).toBe(true);
    expect(tableRow("Bravo")).toBeTruthy();
  });

  it("back from a file returns to the My Files table", async () => {
    await renderAt("/documents");
    await tap(tableRow("Alpha"));
    expect(isShown(viewer())).toBe(true);
    await navigate((h) => h.goBack());
    expect(history.location.pathname).toBe("/documents");
    expect(isShown(folderView())).toBe(true);
    expect(tableRow("Bravo")).toBeTruthy();
  });

  it("back from a file opened in a folder returns to that folder's table", async () => {
    await renderAt("/documents");
    await tap(treeItem("Folder"));
    expect(history.location.pathname).toBe("/documents/folder-c");
    await tap(tableRow("Charlie"));
    expect(viewerTitle()).toBe("Charlie");
    await navigate((h) => h.goBack());
    expect(history.location.pathname).toBe("/documents/folder-c");
    expect(isShown(folderView())).toBe(true);
    expect(tableRow("Charlie")).toBeTruthy();
  });

  it("opening a file starts at the viewer, and back returns to the same scroll position", async () => {
    await renderAt("/documents");
    window.scrollTo(0, 480);
    await tap(tableRow("Alpha"));
    expect(window.scrollY).toBe(VIEWER_TOP);
    expect(columns()[1].style.minHeight).toBe("100vh");
    await navigate((h) => h.goBack());
    expect(window.scrollY).toBe(480);
  });

  it("back and then forward return each page to where it was scrolled", async () => {
    await renderAt("/documents");
    window.scrollTo(0, 480);
    await tap(tableRow("Alpha"));
    window.scrollTo(0, 1200); // reading further down
    await navigate((h) => h.goBack());
    expect(window.scrollY).toBe(480);
    await navigate((h) => h.goForward());
    expect(viewerTitle()).toBe("Alpha");
    expect(window.scrollY).toBe(1200);
  });

  it("leaving for another page and coming back returns to the same scroll position", async () => {
    await renderAt("/documents");
    window.scrollTo(0, 480);
    await navigate((h) => h.push("/connect")); // e.g. from the menu
    window.scrollTo(0, 0);
    await navigate((h) => h.goBack());
    expect(history.location.pathname).toBe("/documents");
    expect(window.scrollY).toBe(480);
  });

  it("a redirect away from a missing item keeps the previous page's position", async () => {
    // A browser clamps the scroll position when the page gets shorter: here,
    // when the viewer is hidden.
    Object.defineProperty(window, "scrollY", {
      configurable: true,
      get: () => (isShown(viewer()) ? scrollY : Math.min(scrollY, 300)),
    });
    await renderAt("/documents");
    await tap(tableRow("Alpha"));
    window.scrollTo(0, 1200); // reading further down
    await navigate((h) => h.push("/documents/missing"));
    expect(history.location.pathname).toBe("/documents");
    await navigate((h) => h.goBack());
    expect(viewerTitle()).toBe("Alpha");
    expect(window.scrollY).toBe(1200);
  });

  it("back restores the position once the folder table is shown again, not before", async () => {
    // A browser clamps the scroll position while the page is short: here,
    // until the folder table below the list is shown again.
    const full = () => isShown(folderView());
    Object.defineProperty(window, "scrollY", {
      configurable: true,
      get: () => (full() ? scrollY : Math.min(scrollY, 300)),
    });
    const scrollTo = window.scrollTo;
    window.scrollTo = (x, y) => scrollTo(0, full() ? y : Math.min(y, 300));
    await renderAt("/documents");
    window.scrollTo(0, 480);
    await tap(tableRow("Alpha"));
    await navigate((h) => h.goBack());
    expect(window.scrollY).toBe(480);
  });

  it("leaving the page hands scroll positions back to the browser", async () => {
    await renderAt("/documents");
    expect(window.history.scrollRestoration).toBe("manual");
    await navigate((h) => h.push("/connect"));
    expect(window.history.scrollRestoration).toBe("auto");
  });

  it("back to the first page loaded returns to the same scroll position", async () => {
    // The first page has no history key in a real browser.
    await renderAt("/documents", { browserHistory: true });
    expect(history.location.key).toBeUndefined();
    window.scrollTo(0, 480);
    await tap(tableRow("Alpha"));
    await act(async () => {
      history.goBack();
      await new Promise((r) => window.addEventListener("popstate", r, { once: true }));
    });
    await settle();
    expect(history.location.pathname).toBe("/documents");
    expect(window.scrollY).toBe(480);
  });

  it("the page, not the browser, restores scroll positions", async () => {
    await renderAt("/documents");
    expect(window.history.scrollRestoration).toBe("manual");
  });

  it("rotating after going back leaves the page where it was scrolled", async () => {
    await renderAt("/documents");
    window.scrollTo(0, 300);
    await tap(tableRow("Alpha"));
    await navigate((h) => h.goBack());
    expect(window.scrollY).toBe(300);
    window.scrollTo(0, 50);
    await rotateTo(1024); // past the breakpoint, as an iPad mini does
    expect(pageBox().style.overflow).toBe("hidden"); // the wide layout
    await rotateTo(744);
    expect(pageBox().style.overflow).toBe("visible"); // the phone layout
    expect(window.scrollY).toBe(50);
  });

  it("rotating with a file open leaves the page where it was scrolled", async () => {
    await renderAt("/documents");
    await tap(tableRow("Alpha"));
    window.scrollTo(0, 1500); // reading further down
    await rotateTo(1024);
    expect(isShown(tree())).toBe(true); // list and PDF side by side
    expect(pdfPage().dataset.height).toBeDefined();
    await rotateTo(744);
    expect(isShown(tree())).toBe(false);
    expect(pdfPage().dataset.width).toBeDefined();
    expect(window.scrollY).toBe(1500);
  });

  it("the PDF fits the screen's width, and the page scrolls to the rest", async () => {
    await renderAt("/documents/doc-a");
    expect(pdfPage().dataset.width).toBe("360");
    expect(pdfPage().dataset.height).toBeUndefined();
    expect(pageBox().style.height).toBe("auto");
  });

  it("the list grows and shrinks as a folder opens and closes", async () => {
    await renderAt("/documents");
    await tap(treeItem("Folder"));
    expect(treeItem("Charlie")).toBeTruthy();
    expect(window.scrollY).toBe(0); // opening a folder doesn't scroll
    expect(tree().style.height).toBe(`${6 * ROW_HEIGHT}px`);
    await tap(treeItem("Folder"));
    expect(treeItem("Charlie")).toBeFalsy();
    expect(tree().style.height).toBe(`${5 * ROW_HEIGHT}px`);
  });

  it("one tap on a folder opens it, and another closes it", async () => {
    await renderAt("/documents");
    await tap(treeItem("Folder"));
    expect(treeItem("Charlie")).toBeTruthy();
    await tap(treeItem("Folder"));
    expect(treeItem("Charlie")).toBeFalsy();
  });

  it("Trash has its own address, so back from a file in it returns there", async () => {
    await renderAt("/documents");
    await tap(treeItem("Trash"));
    expect(history.location.pathname).toBe("/documents/trash");
    await tap(tableRow("Deleted"));
    expect(viewerTitle()).toBe("Deleted");
    await navigate((h) => h.goBack());
    expect(history.location.pathname).toBe("/documents/trash");
    expect(isShown(folderView())).toBe(true);
  });

  it("a link straight to a file opens the PDF", async () => {
    await renderAt("/documents/doc-b");
    expect(isShown(viewer())).toBe(true);
    expect(isShown(tree())).toBe(false);
    expect(viewerTitle()).toBe("Bravo");
  });
});

describe("Documents page on a wide screen", () => {
  beforeEach(() => setScreenWidth(1280));

  it("shows the list and the PDF side by side", async () => {
    await renderAt("/documents");
    await tap(treeItem("Alpha"));
    expect(isShown(tree())).toBe(true);
    expect(isShown(viewer())).toBe(true);
  });

  it("keeps the full-height columns, each scrolling on its own", async () => {
    await renderAt("/documents");
    expect(pageBox().style.height).toBe("100%");
    expect(pageBox().style.overflow).toBe("hidden");
    for (const col of columns()) expect(col.style.height).toBe("100%");
  });

  it("the PDF fits the column's height", async () => {
    await renderAt("/documents/doc-a");
    expect(pdfPage().dataset.height).toBeDefined();
    expect(pdfPage().dataset.width).toBeUndefined();
  });

  it("one click closes an open folder that isn't selected", async () => {
    await renderAt("/documents");
    await tap(treeItem("Folder"));
    await tap(treeItem("Alpha"));
    expect(treeItem("Charlie")).toBeTruthy();
    await tap(treeItem("Folder"));
    expect(treeItem("Charlie")).toBeFalsy();
  });

  it("a link straight to a folder opens it in the list", async () => {
    await renderAt("/documents/folder-c");
    expect(treeItem("Charlie")).toBeTruthy();
  });

  it("opening a folder from the table opens it in the list too", async () => {
    await renderAt("/documents");
    await tap(tableRow("Folder"));
    expect(history.location.pathname).toBe("/documents/folder-c");
    expect(treeItem("Charlie")).toBeTruthy();
  });

  it("opening a folder from the table keeps it open in the list if it already was", async () => {
    await renderAt("/documents");
    await tap(treeItem("Folder"));
    await navigate((h) => h.goBack()); // back to the My Files table
    expect(treeItem("Charlie")).toBeTruthy();
    await tap(tableRow("Folder"));
    expect(treeItem("Charlie")).toBeTruthy();
  });

  it("an address for a missing item is replaced, so back goes past it", async () => {
    await renderAt("/documents");
    await navigate((h) => h.push("/documents/missing"));
    expect(history.location.pathname).toBe("/documents");
    await navigate((h) => h.goBack());
    expect(history.index).toBe(0);
    expect(history.location.pathname).toBe("/documents");
  });

  it("a stale link to a missing item leaves no history entry behind", async () => {
    await renderAt("/documents/missing");
    expect(history.location.pathname).toBe("/documents");
    expect(history.length).toBe(1);
  });

  it("the first button of the path above a file goes to My Files", async () => {
    await renderAt("/documents/doc-a");
    const toast = await import("react-toastify");
    const warn = vi.spyOn(toast.toast, "warning");
    // The path (breadcrumb) is in the viewer column; its first button is the top
    const first = columns()[1].querySelector(".navbar button");
    expect(first.textContent).toBe("");
    await tap(first);
    expect(history.location.pathname).toBe("/documents");
    expect(history.index).toBe(1); // one entry, no redirect
    expect(warn).not.toHaveBeenCalled();
    expect(isShown(folderView())).toBe(true);
  });

  it("opening a file adds one history entry, so one back press undoes it", async () => {
    await renderAt("/documents");
    await tap(treeItem("Alpha"));
    await tap(treeItem("Bravo"));
    await navigate((h) => h.goBack());
    expect(history.location.pathname).toBe("/documents/doc-a");
    expect(viewerTitle()).toBe("Alpha");
  });
});
