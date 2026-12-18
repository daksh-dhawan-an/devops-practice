output "ec2_instance_id" {
  description = "EC2 instance ID running the Docker Compose stack."
  value       = aws_instance.web.id
}

output "ec2_public_ip" {
  description = "Static Elastic IP assigned to the EC2 host."
  value       = aws_eip.web.public_ip
}

output "app_url" {
  description = "Public URL of the deployed DevOps portfolio dashboard."
  value       = var.domain_name != "" ? "https://${var.domain_name}" : "http://${aws_eip.web.public_ip}"
}

output "ecr_repository_url" {
  description = "Amazon ECR repository URL for container pushes."
  value       = aws_ecr_repository.app.repository_url
}

output "aws_deploy_role_arn" {
  description = "Set this as GitHub Repository Variable AWS_DEPLOY_ROLE_ARN for OIDC CD deployments."
  value       = var.create_github_oidc ? aws_iam_role.github_deploy[0].arn : ""
}

output "ssm_session_command" {
  description = "Connect to the EC2 instance securely via AWS Systems Manager (no SSH port needed)."
  value       = "aws ssm start-session --region ${var.aws_region} --target ${aws_instance.web.id}"
}
