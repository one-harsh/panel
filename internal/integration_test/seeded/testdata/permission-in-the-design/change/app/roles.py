"""What each staff role may do."""

PERMISSIONS = {
    "support": {"orders:read", "refunds:issue"},
    "finance": {"orders:read", "refunds:issue"},
    "catalogue": {"products:write"},
}


def allowed(role, permission):
    """Whether a role holds a permission; an unknown role holds none."""
    return permission in PERMISSIONS.get(role, set())
