// Plan-Mode safe markdown projection.
//
// This module is deliberately free of imports and of the DOM: it converts plan
// markdown into a bounded array of plain blocks. The plan panel builds DOM nodes
// from these blocks with textContent, so no plan text can ever reach a markup
// sink.
// Keeping the parser pure also makes it testable without a browser (the Go test
// loads this file with goja), which is why the repository's "no invented trust"
// rule holds here: the parser is the thing that is verified, not the renderer's
// intentions.

export const PLAN_PROPOSAL_HEADLINE = "PLAN ZUR FREIGABE";

export const PLAN_STATUS_LABELS = Object.freeze({
    pending: "WARTET AUF OPERATOR-FREIGABE",
    approved: "FREIGEGEBEN",
    rejected: "ABGELEHNT",
    expired: "ABGELAUFEN",
});

export const PLAN_STATUS_CLASSES = Object.freeze({
    pending: "plan-mode-status-pending",
    approved: "plan-mode-status-approved",
    rejected: "plan-mode-status-rejected",
    expired: "plan-mode-status-expired",
});

const MAX_BLOCKS = 400;
const MAX_BLOCK_CHARS = 4000;
const MAX_HEADING_LEVEL = 6;

export function planStatusLabel(status) {
    return PLAN_STATUS_LABELS[String(status || "").toLowerCase()] || "UNBEKANNT";
}

export function planStatusClass(status) {
    return PLAN_STATUS_CLASSES[String(status || "").toLowerCase()] || "plan-mode-status-unknown";
}

// parsePlanProposal reads the structured observation returned by the
// plan_propose tool. Anything that does not carry a plan id is ignored: a plan
// card without an id could only show a fabricated proposal.
export function parsePlanProposal(value) {
    let parsed = value;
    if (typeof value === "string") {
        const trimmed = value.trim();
        if (!trimmed) return null;
        try {
            parsed = JSON.parse(trimmed);
        } catch (_error) {
            return null;
        }
    }
    if (!parsed || typeof parsed !== "object" || Array.isArray(parsed)) return null;
    const planId = typeof parsed.plan_id === "string" ? parsed.plan_id.trim() : "";
    if (!/^[A-Za-z0-9][A-Za-z0-9_.-]{0,79}$/.test(planId)) return null;
    return {
        planId,
        objective: typeof parsed.objective === "string" ? parsed.objective : "",
        headline: typeof parsed.headline === "string" ? parsed.headline : "",
        status: typeof parsed.plan_status === "string" ? parsed.plan_status : "pending",
    };
}

function clampText(text) {
    const value = String(text == null ? "" : text);
    if (value.length <= MAX_BLOCK_CHARS) return value;
    return value.slice(0, MAX_BLOCK_CHARS) + " …";
}

// parsePlanMarkdown returns blocks of plain data:
//   {type:"heading", level, text}
//   {type:"paragraph", text}
//   {type:"list", ordered, items:[text]}
//   {type:"code", text}
//   {type:"quote", text}
//   {type:"rule"}
// No block contains HTML; rendering is the caller's DOM construction.
export function parsePlanMarkdown(markdown) {
    const blocks = [];
    const source = String(markdown == null ? "" : markdown).replace(/\r\n?/g, "\n");
    if (!source.trim()) return blocks;

    const pushBlock = (block) => {
        if (blocks.length >= MAX_BLOCKS) return false;
        blocks.push(block);
        return true;
    };

    let paragraph = [];
    let list = null;
    let code = null;
    let quote = [];

    const flushParagraph = () => {
        if (paragraph.length) {
            pushBlock({ type: "paragraph", text: clampText(paragraph.join(" ")) });
            paragraph = [];
        }
    };
    const flushList = () => {
        if (list && list.items.length) {
            pushBlock({ type: "list", ordered: list.ordered, items: list.items.map(clampText) });
        }
        list = null;
    };
    const flushQuote = () => {
        if (quote.length) {
            pushBlock({ type: "quote", text: clampText(quote.join(" ")) });
            quote = [];
        }
    };
    const flushAll = () => {
        flushParagraph();
        flushList();
        flushQuote();
    };

    for (const rawLine of source.split("\n")) {
        const line = rawLine;
        const trimmed = line.trim();

        if (code !== null) {
            if (trimmed.startsWith("```")) {
                pushBlock({ type: "code", text: clampText(code.join("\n")) });
                code = null;
            } else {
                code.push(line);
            }
            continue;
        }

        if (trimmed.startsWith("```")) {
            flushAll();
            code = [];
            continue;
        }

        if (!trimmed) {
            flushAll();
            continue;
        }

        const headingMatch = /^(#{1,6})\s+(.*)$/.exec(trimmed);
        if (headingMatch) {
            flushAll();
            pushBlock({
                type: "heading",
                level: Math.min(headingMatch[1].length, MAX_HEADING_LEVEL),
                text: clampText(headingMatch[2].trim()),
            });
            continue;
        }

        if (/^([-*_])\1{2,}$/.test(trimmed)) {
            flushAll();
            pushBlock({ type: "rule" });
            continue;
        }

        const unordered = /^[-*+]\s+(.*)$/.exec(trimmed);
        const ordered = /^(\d+)[.)]\s+(.*)$/.exec(trimmed);
        if (unordered || ordered) {
            flushParagraph();
            flushQuote();
            const isOrdered = Boolean(ordered);
            if (!list || list.ordered !== isOrdered) {
                flushList();
                list = { ordered: isOrdered, items: [] };
            }
            list.items.push(clampText((unordered ? unordered[1] : ordered[2]).trim()));
            continue;
        }

        const quoteMatch = /^>\s?(.*)$/.exec(trimmed);
        if (quoteMatch) {
            flushParagraph();
            flushList();
            quote.push(clampText(quoteMatch[1].trim()));
            continue;
        }

        if (list) flushList();
        if (quote.length) flushQuote();
        paragraph.push(trimmed);
    }

    if (code !== null) pushBlock({ type: "code", text: clampText(code.join("\n")) });
    flushAll();
    return blocks;
}
