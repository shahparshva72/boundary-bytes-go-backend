-- CreateTable
-- One row per "Chase 300" game. The API draws the squads, validates every
-- pick and simulates the chase, so the row holds the whole game: "state" is
-- the draft, "lineup" and "result" are set when the chase has been played.
-- Nothing here identifies who played: a submitted run is an anonymous
-- leaderboard entry.
CREATE TABLE "chase_run" (
    "id" TEXT NOT NULL,
    "league" TEXT NOT NULL,
    "seed" BIGINT NOT NULL,
    "version" INTEGER NOT NULL DEFAULT 0,
    "state" JSONB NOT NULL,
    "lineup" JSONB,
    "result" JSONB,
    "runs" INTEGER,
    "wickets" INTEGER,
    "balls" INTEGER,
    "chased" BOOLEAN,
    "created_at" TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
    "finished_at" TIMESTAMP(3),
    "submitted_at" TIMESTAMP(3),

    CONSTRAINT "chase_run_pkey" PRIMARY KEY ("id")
);

-- CreateIndex
CREATE INDEX "chase_run_leaderboard_idx" ON "chase_run"("league", "submitted_at") WHERE "submitted_at" IS NOT NULL;

-- CreateIndex
CREATE INDEX "chase_run_unsubmitted_created_at_idx" ON "chase_run"("created_at") WHERE "submitted_at" IS NULL;
