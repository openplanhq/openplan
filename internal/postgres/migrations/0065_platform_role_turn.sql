-- Platform role changes take turns (#1007): each starts by updating this one
-- row, so a second change waits for the first to commit, then reads what it
-- left. Without it two admins removing each other could both succeed and leave
-- nobody. The row must stay: with none to update, nothing would wait.
create table platform_role_turn (
    only_row boolean primary key default true check (only_row),
    changes  bigint not null default 0
);

insert into platform_role_turn default values;
