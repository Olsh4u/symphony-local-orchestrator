defmodule SymphonyElixir.Tracker.Local do
  @moduledoc "Local, disk-backed personal lab queue. Review does not remove workspaces."
  @behaviour SymphonyElixir.Tracker

  alias SymphonyElixir.Config
  alias SymphonyElixir.Tracker.Issue

  @impl true
  def validate_config(settings) do
    if is_binary(settings.provider["path"]) and File.dir?(path(settings)),
      do: :ok,
      else: {:error, :missing_local_tracker_directory}
  end

  @impl true
  def secret_environment_names(_settings), do: []

  @impl true
  def fetch_issues_by_states(states) do
    with {:ok, issues} <- read_issues(Config.settings!().tracker) do
      {:ok, Enum.filter(issues, &(&1.state in states))}
    end
  end

  @impl true
  def fetch_issues_by_ids(ids) do
    with {:ok, issues} <- read_issues(Config.settings!().tracker) do
      {:ok, Enum.filter(issues, &(&1.id in ids))}
    end
  end

  @impl true
  def agent_tool_specs do
    [%{
      "name" => "local_review",
      "description" => "Mark the current task ready for HUMAN review, only after editing and running checks. Preserve its workspace.",
      "inputSchema" => %{
        "type" => "object",
        "required" => ["summary"],
        "additionalProperties" => false,
        "properties" => %{"summary" => %{"type" => "string"}}
      }
    }]
  end

  @impl true
  def execute_agent_tool("local_review", %{"summary" => summary}, opts)
      when is_binary(summary) and byte_size(summary) > 0 and byte_size(summary) <= 16_384 do
    with %Issue{id: id} <- opts[:issue],
         true <- valid_id?(id),
         settings when is_map(settings) <- opts[:tracker_settings],
         dir <- path(settings),
         true <- File.regular?(Path.join(dir, id <> ".json")),
         :ok <- File.write(Path.join(dir, id <> ".review"), summary, [:exclusive]) do
      result(true, "Ready for human review. Workspace retained.")
    else
      {:error, :eexist} -> result(true, "Already in review. Workspace retained.")
      _ -> result(false, "Unable to mark current task for review.")
    end
  end

  def execute_agent_tool(_, _, _), do: result(false, "Invalid local_review request.")

  @doc false
  @spec read_issues(map()) :: {:ok, [Issue.t()]} | {:error, term()}
  def read_issues(settings) do
    dir = path(settings)
    with {:ok, names} <- File.ls(dir) do
      names
      |> Enum.filter(&String.ends_with?(&1, ".json"))
      |> Enum.sort()
      |> Enum.reduce_while({:ok, []}, fn name, {:ok, acc} ->
        case read_issue(dir, name) do
          {:ok, issue} -> {:cont, {:ok, [issue | acc]}}
          error -> {:halt, error}
        end
      end)
    end
  end

  defp read_issue(dir, name) do
    id = Path.rootname(name)
    with true <- valid_id?(id),
         {:ok, raw} <- File.read(Path.join(dir, name)),
         {:ok, %{"title" => title, "description" => description}} <- JSON.decode(raw),
         true <- is_binary(title) and is_binary(description) do
      state = cond do
        File.exists?(Path.join(dir, id <> ".review")) -> "review"
        File.exists?(Path.join(dir, id <> ".paused")) -> "paused"
        true -> "ready"
      end
      {:ok, %Issue{id: id, identifier: id, title: title, description: description,
                   state: state, dispatchable: state == "ready", priority: 2}}
    else
      _ -> {:error, {:invalid_local_task, name}}
    end
  end

  defp valid_id?(id), do: is_binary(id) and Regex.match?(~r/\ALAB-[a-f0-9]{12}\z/, id)
  defp path(settings), do: settings.provider["path"] |> Path.expand()
  defp result(ok, message) do
    %{"success" => ok, "output" => message,
      "contentItems" => [%{"type" => "inputText", "text" => message}]}
  end
end
