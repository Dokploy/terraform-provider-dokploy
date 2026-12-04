# Import by Dokploy application id. The docker registry password is not
# returned by Dokploy, so it shows a diff on the first plan.
terraform import dokploy_application.web <applicationId>
