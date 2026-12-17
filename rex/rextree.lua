-- rextree in the Rex command palette: "Open File Tree" opens the tree beside
-- the Claude Code or Codex in the pane you're in, the same as `! rextree open`.
-- Copy this file into ~/.config/rex/ and add to init.lua:
--
--     pcall(function() require("rextree").setup{} end)
--
-- setup{ bin = "/path/to/rextree", key = "alt+cmd+e", side = "left" } picks
-- the program, binds a key, and opens the tree on Claude's left. All are
-- optional.

local M = {}

local config = { bin = nil, key = nil, side = nil }

local function home() return os.getenv("HOME") or "" end

-- bin finds rextree where the install script and Homebrew put it. Rex's own
-- PATH may not have those folders.
local function bin()
  if config.bin then return config.bin end
  for _, p in ipairs({
    home() .. "/.local/bin/rextree",
    "/opt/homebrew/bin/rextree",
    "/usr/local/bin/rextree",
    "/home/linuxbrew/.linuxbrew/bin/rextree",
  }) do
    local r = rex.exec({ "test", "-x", p }, { stdout = false, stderr = false })
    if r and r.ok then return p end
  end
  return "rextree"
end

rex.action{
  name = "rextree_open",
  title = "Open File Tree",
  description = "rextree beside the Claude Code or Codex in this pane: the files it reads and edits light up",
  category = "rextree",
  keywords = "rextree file tree files claude codex explorer sidebar",
  run = function(ctx)
    if not (ctx and ctx.block_id) then error("run Open File Tree from a Claude Code or Codex pane", 0) end
    local cmd = { bin(), "open", "--block", ctx.block_id }
    if config.side then
      table.insert(cmd, "--side")
      table.insert(cmd, config.side)
    end
    local r, err = rex.exec(cmd, { timeout = 15 })
    if r == nil then error("couldn't run rextree: " .. tostring(err), 0) end
    if not r.ok then
      local msg = (r.stderr ~= "" and r.stderr or r.stdout):gsub("^rextree: ", ""):gsub("%s+$", "")
      error(msg ~= "" and msg or "rextree open failed", 0)
    end
  end,
}

function M.setup(opts)
  opts = opts or {}
  config.bin = opts.bin
  config.side = opts.side
  if opts.key then rex.bind(opts.key, "rextree_open") end
  return M
end

return M
