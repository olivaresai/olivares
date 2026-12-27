-- SPDX-FileCopyrightText: 2026 Olivares AI
-- SPDX-License-Identifier: AGPL-3.0-only
-- Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
--
-- A document is identified within its source: two sources of one kind may hold the same
-- document id. knowledge_document_source_uniq, which the table declaration creates before
-- this runs, replaces this index.
DROP INDEX IF EXISTS public.knowledge_document_uniq;
